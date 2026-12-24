package postgres

import (
	"context"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/rojoherrero/rivendell-forge-commissions/internal/adapter/postgres/sqlcgen"
	"github.com/rojoherrero/rivendell-forge-commissions/internal/app"
)

// UnitOfWork executes transactional boundaries over pgxpool and wakes the OutboxRelay on commit.
type UnitOfWork struct {
	pool    *pgxpool.Pool
	encode  EventEncoder
	onWrite func()
}

func NewUnitOfWork(pool *pgxpool.Pool, encode EventEncoder, onWrite func()) *UnitOfWork {
	return &UnitOfWork{
		pool:    pool,
		encode:  encode,
		onWrite: onWrite,
	}
}

func (u *UnitOfWork) WithinTx(ctx context.Context, fn func(ctx context.Context, repos app.TxRepositories) error) error {
	tx, err := u.pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return fmt.Errorf("begin tx: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	q := sqlcgen.New(tx)
	wroteOutbox := false
	repos := app.TxRepositories{
		Commissions:     &commissionRepo{q: q},
		Smiths:          &smithProjectionRepo{q: q},
		ProcessedEvents: &processedEventsRepo{q: q},
		Outbox:          &outboxEventWriter{q: q, encode: u.encode, written: &wroteOutbox},
	}

	if err := fn(ctx, repos); err != nil {
		return err
	}
	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("commit tx: %w", err)
	}
	if wroteOutbox && u.onWrite != nil {
		u.onWrite()
	}
	return nil
}
