package nats

import (
	"context"
	"fmt"
	"time"

	"github.com/nats-io/nats.go"
	"github.com/nats-io/nats.go/jetstream"
	"github.com/rojoherrero/rivendell-forge-commissions/internal/observability"
)

type jetStreamMsgPublisher interface {
	PublishMsg(ctx context.Context, msg *nats.Msg, opts ...jetstream.PublishOpt) (*jetstream.PubAck, error)
}

// Publisher publishes commission events to FORGE_COMMISSIONS and poison messages to FORGE_DLQ.
type Publisher struct {
	js                jetStreamMsgPublisher
	commissionsStream string
	dlqStream         string
}

func NewPublisher(js jetstream.JetStream, commissionsStream, dlqStream string) *Publisher {
	return &Publisher{
		js:                js,
		commissionsStream: commissionsStream,
		dlqStream:         dlqStream,
	}
}

func EnsureStreams(ctx context.Context, js jetstream.JetStream, commissionsStream, dlqStream string) error {
	if _, err := js.CreateOrUpdateStream(ctx, jetstream.StreamConfig{
		Name:      commissionsStream,
		Subjects:  []string{"forge.commissions.v1.>"},
		Storage:   jetstream.FileStorage,
		Retention: jetstream.LimitsPolicy,
		MaxAge:    7 * 24 * time.Hour,
	}); err != nil {
		return fmt.Errorf("ensure stream %s: %w", commissionsStream, err)
	}
	if _, err := js.CreateOrUpdateStream(ctx, jetstream.StreamConfig{
		Name:      dlqStream,
		Subjects:  []string{"forge.dlq.>"},
		Storage:   jetstream.FileStorage,
		Retention: jetstream.LimitsPolicy,
		MaxAge:    30 * 24 * time.Hour,
	}); err != nil {
		return fmt.Errorf("ensure stream %s: %w", dlqStream, err)
	}
	return nil
}

func (p *Publisher) PublishRaw(ctx context.Context, subject, eventID, correlationID, causationID string, payload []byte) error {
	msg := nats.NewMsg(subject)
	msg.Data = payload
	msg.Header.Set("Nats-Msg-Id", eventID)
	if correlationID != "" {
		msg.Header.Set("X-Correlation-Id", correlationID)
	}
	if causationID != "" {
		msg.Header.Set("X-Causation-Id", causationID)
	}
	observability.InjectTraceHeaders(ctx, msg.Header.Set)

	if _, err := p.js.PublishMsg(ctx, msg); err != nil {
		return fmt.Errorf("publish %s: %w", subject, err)
	}
	return nil
}

func (p *Publisher) PublishDLQ(ctx context.Context, origSubject, reason, consumer string, deliveries uint64, payload []byte) error {
	msg := nats.NewMsg("forge.dlq." + origSubject)
	msg.Data = payload
	msg.Header.Set("X-DLQ-Original-Subject", origSubject)
	msg.Header.Set("X-DLQ-Reason", reason)
	msg.Header.Set("X-DLQ-Consumer", consumer)
	msg.Header.Set("X-DLQ-Deliveries", fmt.Sprintf("%d", deliveries))
	observability.InjectTraceHeaders(ctx, msg.Header.Set)

	if _, err := p.js.PublishMsg(ctx, msg); err != nil {
		return fmt.Errorf("publish dlq %s: %w", origSubject, err)
	}
	return nil
}
