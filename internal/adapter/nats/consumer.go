package nats

import (
	"context"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/nats-io/nats.go/jetstream"
	"github.com/rojoherrero/rivendell-forge-commissions/internal/domain"
	"github.com/rojoherrero/rivendell-forge-commissions/internal/observability"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/trace"
)

// EventHandler is the narrow consumer-side interface implemented by app.EventSyncService.
type EventHandler interface {
	HandleSmithOnboarded(ctx context.Context, subject string, ev domain.SmithOnboardedEvent) error
	HandleSmithProfileUpdated(ctx context.Context, subject string, ev domain.SmithProfileUpdatedEvent) error
	HandleSmithAvailabilityChanged(ctx context.Context, subject string, ev domain.SmithAvailabilityChangedEvent) error
	HandleSmithDeactivated(ctx context.Context, subject string, ev domain.SmithDeactivatedEvent) error
	HandleMaterialsReleased(ctx context.Context, subject string, ev domain.MaterialsReleasedEvent) error
}

// DLQPublisher routes poison/exhausted messages to FORGE_DLQ.
type DLQPublisher interface {
	PublishDLQ(ctx context.Context, origSubject, reason, consumer string, deliveries uint64, payload []byte) error
}

type ConsumerConfig struct {
	Stream        string
	Durable       string
	FilterSubject string
	MaxDeliver    int
	NakDelay      time.Duration
}

// PullConsumer runs a durable JetStream pull consumer with W3C trace extraction and DLQ handling.
type PullConsumer struct {
	js         jetstream.JetStream
	cfg        ConsumerConfig
	handler    EventHandler
	dlq        DLQPublisher
	logger     *slog.Logger
	retryDelay time.Duration
}

func NewPullConsumer(js jetstream.JetStream, cfg ConsumerConfig, handler EventHandler, dlq DLQPublisher, logger *slog.Logger) *PullConsumer {
	if cfg.MaxDeliver <= 0 {
		cfg.MaxDeliver = 5
	}
	if cfg.NakDelay <= 0 {
		cfg.NakDelay = 2 * time.Second
	}
	if logger == nil {
		logger = slog.Default()
	}
	return &PullConsumer{
		js:         js,
		cfg:        cfg,
		handler:    handler,
		dlq:        dlq,
		logger:     logger,
		retryDelay: 2 * time.Second,
	}
}

func (c *PullConsumer) Run(ctx context.Context) {
	for ctx.Err() == nil {
		cons, err := c.ensureConsumer(ctx)
		if err != nil {
			c.logger.WarnContext(ctx, "waiting for JetStream stream/consumer", "stream", c.cfg.Stream, "durable", c.cfg.Durable, "err", err)
			select {
			case <-ctx.Done():
				return
			case <-time.After(c.retryDelay):
				continue
			}
		}

		cc, err := cons.Consume(func(msg jetstream.Msg) {
			c.processMessage(ctx, msg)
		})
		if err != nil {
			c.logger.ErrorContext(ctx, "start JetStream consume failed", "durable", c.cfg.Durable, "err", err)
			select {
			case <-ctx.Done():
				return
			case <-time.After(c.retryDelay):
				continue
			}
		}

		select {
		case <-ctx.Done():
			cc.Drain()
			return
		case <-cc.Closed():
			if ctx.Err() != nil {
				return
			}
			c.logger.WarnContext(ctx, "JetStream consume closed unexpectedly; reconnecting", "stream", c.cfg.Stream, "durable", c.cfg.Durable)
			select {
			case <-ctx.Done():
				return
			case <-time.After(c.retryDelay):
			}
		}
	}
}

func (c *PullConsumer) ensureConsumer(ctx context.Context) (jetstream.Consumer, error) {
	stream, err := c.js.Stream(ctx, c.cfg.Stream)
	if err != nil {
		return nil, err
	}
	return stream.CreateOrUpdateConsumer(ctx, jetstream.ConsumerConfig{
		Durable:       c.cfg.Durable,
		AckPolicy:     jetstream.AckExplicitPolicy,
		DeliverPolicy: jetstream.DeliverAllPolicy,
		FilterSubject: c.cfg.FilterSubject,
		MaxDeliver:    c.cfg.MaxDeliver + 3,
	})
}

func (c *PullConsumer) processMessage(ctx context.Context, msg jetstream.Msg) {
	subject := msg.Subject()
	headers := msg.Headers()
	tp, ts := extractTraceHeaders(headers)
	parentCtx := observability.ExtractTraceContext(ctx, tp, ts)

	tracer := otel.Tracer(observability.TracerName)
	spanCtx, span := tracer.Start(
		parentCtx,
		"nats.consume "+subject,
		trace.WithSpanKind(trace.SpanKindConsumer),
		trace.WithAttributes(
			attribute.String("messaging.system", "nats"),
			attribute.String("messaging.destination.name", subject),
			attribute.String("messaging.consumer.name", c.cfg.Durable),
		),
	)
	defer span.End()

	deliveries := uint64(1)
	if meta, err := msg.Metadata(); err == nil && meta != nil {
		deliveries = meta.NumDelivered
	}

	decodeErr, handleErr := DispatchEvent(spanCtx, subject, msg.Data(), c.handler)
	if decodeErr != nil {
		span.RecordError(decodeErr)
		span.SetStatus(codes.Error, decodeErr.Error())
		c.routeToDLQAndTerm(spanCtx, msg, "decode_error", deliveries)
		return
	}
	if handleErr != nil {
		span.RecordError(handleErr)
		span.SetStatus(codes.Error, handleErr.Error())
		if int(deliveries) >= c.cfg.MaxDeliver {
			c.routeToDLQAndTerm(spanCtx, msg, "max_deliver_exceeded", deliveries)
			return
		}
		c.logger.WarnContext(spanCtx, "event processing failed; nak with delay", "subject", subject, "deliveries", deliveries, "err", handleErr)
		_ = msg.NakWithDelay(c.cfg.NakDelay)
		return
	}

	_ = msg.Ack()
}

func (c *PullConsumer) routeToDLQAndTerm(ctx context.Context, msg jetstream.Msg, reason string, deliveries uint64) {
	if c.dlq != nil {
		if err := c.dlq.PublishDLQ(ctx, msg.Subject(), reason, c.cfg.Durable, deliveries, msg.Data()); err != nil {
			c.logger.ErrorContext(ctx, "failed to publish poison message to DLQ; naking for retry",
				"subject", msg.Subject(),
				"reason", reason,
				"deliveries", deliveries,
				"err", err,
			)
			_ = msg.NakWithDelay(c.cfg.NakDelay)
			return
		}
	}
	_ = msg.Term()
}

// DispatchEvent decodes payload by subject and invokes the corresponding handler method.
func DispatchEvent(ctx context.Context, subject string, payload []byte, handler EventHandler) (decodeErr error, handleErr error) {
	switch subject {
	case "forge.smiths.v1.onboarded":
		ev, err := DecodeSmithOnboarded(payload)
		if err != nil {
			return err, nil
		}
		return nil, handler.HandleSmithOnboarded(ctx, subject, ev)

	case "forge.smiths.v1.profile_updated":
		ev, err := DecodeSmithProfileUpdated(payload)
		if err != nil {
			return err, nil
		}
		return nil, handler.HandleSmithProfileUpdated(ctx, subject, ev)

	case "forge.smiths.v1.availability_changed":
		ev, err := DecodeSmithAvailabilityChanged(payload)
		if err != nil {
			return err, nil
		}
		return nil, handler.HandleSmithAvailabilityChanged(ctx, subject, ev)

	case "forge.smiths.v1.deactivated":
		ev, err := DecodeSmithDeactivated(payload)
		if err != nil {
			return err, nil
		}
		return nil, handler.HandleSmithDeactivated(ctx, subject, ev)

	case "forge.materials.v1.released":
		ev, err := DecodeMaterialsReleased(payload)
		if err != nil {
			return err, nil
		}
		return nil, handler.HandleMaterialsReleased(ctx, subject, ev)

	default:
		return fmt.Errorf("unexpected event subject %q", subject), nil
	}
}

func extractTraceHeaders(h map[string][]string) (traceparent, tracestate string) {
	for k, vals := range h {
		if len(vals) == 0 {
			continue
		}
		switch strings.ToLower(k) {
		case observability.HeaderTraceparent:
			traceparent = vals[0]
		case observability.HeaderTracestate:
			tracestate = vals[0]
		}
	}
	return traceparent, tracestate
}
