package postgres

import (
	"context"
	"log/slog"
	"time"

	"github.com/rojoherrero/rivendell-forge-commissions/internal/observability"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/trace"
)

// RawEventPublisher publishes an already-encoded outbox message to NATS JetStream.
type RawEventPublisher interface {
	PublishRaw(ctx context.Context, subject, eventID, correlationID, causationID string, payload []byte) error
}

// OutboxRelayConfig tunes polling and retry backoff for the Transactional Outbox relay.
type OutboxRelayConfig struct {
	PollInterval   time.Duration
	BatchSize      int
	PublishTimeout time.Duration
	BaseBackoff    time.Duration
	MaxBackoff     time.Duration
}

// OutboxRelay asynchronously drains outbox_events into NATS JetStream with OTel PRODUCER spans.
type OutboxRelay struct {
	store     OutboxStore
	publisher RawEventPublisher
	cfg       OutboxRelayConfig
	logger    *slog.Logger
	notify    chan struct{}
}

func NewOutboxRelay(store OutboxStore, publisher RawEventPublisher, cfg OutboxRelayConfig, logger *slog.Logger) *OutboxRelay {
	if cfg.PollInterval <= 0 {
		cfg.PollInterval = 250 * time.Millisecond
	}
	if cfg.BatchSize <= 0 {
		cfg.BatchSize = 50
	}
	if cfg.PublishTimeout <= 0 {
		cfg.PublishTimeout = 5 * time.Second
	}
	if cfg.BaseBackoff <= 0 {
		cfg.BaseBackoff = time.Second
	}
	if cfg.MaxBackoff <= 0 {
		cfg.MaxBackoff = time.Minute
	}
	if logger == nil {
		logger = slog.Default()
	}
	return &OutboxRelay{
		store:     store,
		publisher: publisher,
		cfg:       cfg,
		logger:    logger,
		notify:    make(chan struct{}, 1),
	}
}

// Notify wakes the relay immediately after a transaction commits outbox rows.
func (r *OutboxRelay) Notify() {
	select {
	case r.notify <- struct{}{}:
	default:
	}
}

// Run drains outbox_events until ctx is cancelled.
func (r *OutboxRelay) Run(ctx context.Context) {
	ticker := time.NewTicker(r.cfg.PollInterval)
	defer ticker.Stop()

	for {
		r.drainAll(ctx)
		select {
		case <-ctx.Done():
			return
		case <-r.notify:
		case <-ticker.C:
		}
	}
}

func (r *OutboxRelay) drainAll(ctx context.Context) {
	for ctx.Err() == nil {
		n, err := r.ProcessBatch(ctx)
		if err != nil {
			r.logger.ErrorContext(ctx, "outbox relay batch failed", "err", err)
			return
		}
		if n < r.cfg.BatchSize {
			return
		}
	}
}

// ProcessBatch claims and publishes one batch of pending outbox events.
func (r *OutboxRelay) ProcessBatch(ctx context.Context) (int, error) {
	batch, err := r.store.BeginBatch(ctx, r.cfg.BatchSize)
	if err != nil {
		return 0, err
	}
	defer func() { _ = batch.Rollback(ctx) }()

	records := batch.Records()
	if len(records) == 0 {
		return 0, nil
	}

	tracer := otel.Tracer(observability.TracerName)
	for _, rec := range records {
		parentCtx := observability.ExtractTraceContext(ctx, rec.Traceparent, rec.Tracestate)
		spanCtx, span := tracer.Start(
			parentCtx,
			"nats.publish "+rec.Subject,
			trace.WithSpanKind(trace.SpanKindProducer),
			trace.WithAttributes(
				attribute.String("messaging.system", "nats"),
				attribute.String("messaging.destination.name", rec.Subject),
				attribute.String("messaging.message.id", rec.EventID.String()),
			),
		)

		pubCtx, cancel := context.WithTimeout(spanCtx, r.cfg.PublishTimeout)
		pubErr := r.publisher.PublishRaw(
			pubCtx,
			rec.Subject,
			rec.EventID.String(),
			rec.CorrelationID,
			rec.CausationID,
			rec.Payload,
		)
		cancel()

		if pubErr != nil {
			span.RecordError(pubErr)
			span.SetStatus(codes.Error, pubErr.Error())
			span.End()

			nextAt := time.Now().UTC().Add(r.backoff(rec.Attempts))
			if err := batch.Reschedule(ctx, rec.ID, nextAt, pubErr.Error()); err != nil {
				return 0, err
			}
			r.logger.WarnContext(spanCtx, "outbox publish failed; rescheduled", "event_id", rec.EventID, "subject", rec.Subject, "err", pubErr)
			continue
		}

		span.End()
		if err := batch.MarkPublished(ctx, rec.ID); err != nil {
			return 0, err
		}
	}

	if err := batch.Commit(ctx); err != nil {
		return 0, err
	}
	return len(records), nil
}

func (r *OutboxRelay) backoff(attempts int) time.Duration {
	delay := r.cfg.BaseBackoff
	for i := 0; i < attempts && delay < r.cfg.MaxBackoff; i++ {
		delay *= 2
	}
	if delay > r.cfg.MaxBackoff {
		return r.cfg.MaxBackoff
	}
	return delay
}
