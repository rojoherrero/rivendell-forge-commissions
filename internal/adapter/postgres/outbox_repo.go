package postgres

import (
	"context"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/rojoherrero/rivendell-forge-commissions/internal/adapter/postgres/sqlcgen"
	"github.com/rojoherrero/rivendell-forge-commissions/internal/domain"
	"github.com/rojoherrero/rivendell-forge-commissions/internal/observability"
)

// EncodedEvent is a serialized domain event ready to persist in outbox_events.
type EncodedEvent struct {
	EventID       uuid.UUID
	Subject       string
	Payload       []byte
	CorrelationID string
	CausationID   string
}

// EventEncoder serializes domain events into Protobuf wire payloads.
type EventEncoder func(event domain.DomainEvent) (EncodedEvent, error)

// OutboxRecord represents one locked pending row in outbox_events.
type OutboxRecord struct {
	ID            int64
	EventID       uuid.UUID
	Subject       string
	Payload       []byte
	CorrelationID string
	CausationID   string
	Traceparent   string
	Tracestate    string
	Attempts      int
}

type outboxEventWriter struct {
	q       sqlcgen.Querier
	encode  EventEncoder
	written *bool
}

func (w *outboxEventWriter) Enqueue(ctx context.Context, event domain.DomainEvent) error {
	encoded, err := w.encode(event)
	if err != nil {
		return fmt.Errorf("encode outbox event: %w", err)
	}
	tp, ts := observability.CaptureTraceContext(ctx)
	if err := w.q.InsertOutboxEvent(ctx, sqlcgen.InsertOutboxEventParams{
		EventID:       encoded.EventID,
		Subject:       encoded.Subject,
		Payload:       encoded.Payload,
		CorrelationID: encoded.CorrelationID,
		CausationID:   encoded.CausationID,
		Traceparent:   tp,
		Tracestate:    ts,
	}); err != nil {
		return fmt.Errorf("insert outbox event: %w", err)
	}
	*w.written = true
	return nil
}

// OutboxBatch scopes one FOR UPDATE SKIP LOCKED relay transaction.
type OutboxBatch interface {
	Records() []OutboxRecord
	MarkPublished(ctx context.Context, id int64) error
	Reschedule(ctx context.Context, id int64, nextAttemptAt time.Time, lastError string) error
	Commit(ctx context.Context) error
	Rollback(ctx context.Context) error
}

// OutboxStore claims batches of pending outbox records.
type OutboxStore interface {
	BeginBatch(ctx context.Context, limit int) (OutboxBatch, error)
}

type pgOutboxStore struct {
	pool *pgxpool.Pool
}

func NewOutboxStore(pool *pgxpool.Pool) OutboxStore {
	return &pgOutboxStore{pool: pool}
}

func (s *pgOutboxStore) BeginBatch(ctx context.Context, limit int) (OutboxBatch, error) {
	tx, err := s.pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return nil, err
	}
	q := sqlcgen.New(tx)
	rows, err := q.LockPendingOutboxEvents(ctx, int32(limit))
	if err != nil {
		_ = tx.Rollback(ctx)
		return nil, err
	}
	records := make([]OutboxRecord, 0, len(rows))
	for _, r := range rows {
		records = append(records, OutboxRecord{
			ID:            r.ID,
			EventID:       r.EventID,
			Subject:       r.Subject,
			Payload:       r.Payload,
			CorrelationID: r.CorrelationID,
			CausationID:   r.CausationID,
			Traceparent:   r.Traceparent,
			Tracestate:    r.Tracestate,
			Attempts:      int(r.Attempts),
		})
	}
	return &pgOutboxBatch{tx: tx, q: q, records: records}, nil
}

type pgOutboxBatch struct {
	tx      pgx.Tx
	q       sqlcgen.Querier
	records []OutboxRecord
}

func (b *pgOutboxBatch) Records() []OutboxRecord { return b.records }

func (b *pgOutboxBatch) MarkPublished(ctx context.Context, id int64) error {
	return b.q.MarkOutboxEventPublished(ctx, id)
}

func (b *pgOutboxBatch) Reschedule(ctx context.Context, id int64, nextAttemptAt time.Time, lastError string) error {
	return b.q.RescheduleOutboxEvent(ctx, sqlcgen.RescheduleOutboxEventParams{
		ID:            id,
		NextAttemptAt: nextAttemptAt,
		LastError:     lastError,
	})
}

func (b *pgOutboxBatch) Commit(ctx context.Context) error   { return b.tx.Commit(ctx) }
func (b *pgOutboxBatch) Rollback(ctx context.Context) error { return b.tx.Rollback(ctx) }
