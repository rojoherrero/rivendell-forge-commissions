package postgres

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/rojoherrero/rivendell-forge-commissions/internal/adapter/postgres/sqlcgen"
	"github.com/rojoherrero/rivendell-forge-commissions/internal/domain"
)

type fakeQuerier struct {
	commRow      sqlcgen.Commission
	smithRow     sqlcgen.SmithProjection
	getErr       error
	updateRows   int64
	processedRow int64
	outboxCount  int
}

func (f *fakeQuerier) CountCommissions(context.Context, sqlcgen.CountCommissionsParams) (int64, error) {
	return 1, nil
}
func (f *fakeQuerier) DeleteCommissionMaterials(context.Context, uuid.UUID) error { return nil }
func (f *fakeQuerier) GetCommissionByID(context.Context, uuid.UUID) (sqlcgen.Commission, error) {
	return f.commRow, f.getErr
}
func (f *fakeQuerier) GetCommissionByReservationID(context.Context, *uuid.UUID) (sqlcgen.Commission, error) {
	return f.commRow, f.getErr
}
func (f *fakeQuerier) GetSmithProjectionByID(context.Context, uuid.UUID) (sqlcgen.SmithProjection, error) {
	return f.smithRow, f.getErr
}
func (f *fakeQuerier) InsertCommission(context.Context, sqlcgen.InsertCommissionParams) error {
	return nil
}
func (f *fakeQuerier) InsertCommissionMaterial(context.Context, sqlcgen.InsertCommissionMaterialParams) error {
	return nil
}
func (f *fakeQuerier) InsertOutboxEvent(context.Context, sqlcgen.InsertOutboxEventParams) error {
	f.outboxCount++
	return nil
}
func (f *fakeQuerier) InsertProcessedEvent(context.Context, sqlcgen.InsertProcessedEventParams) (int64, error) {
	return f.processedRow, nil
}
func (f *fakeQuerier) ListCommissionMaterials(context.Context, uuid.UUID) ([]sqlcgen.CommissionMaterial, error) {
	return []sqlcgen.CommissionMaterial{{CommissionID: f.commRow.ID, MaterialID: uuid.New(), Quantity: 2}}, nil
}
func (f *fakeQuerier) ListCommissions(context.Context, sqlcgen.ListCommissionsParams) ([]sqlcgen.Commission, error) {
	return []sqlcgen.Commission{f.commRow}, nil
}
func (f *fakeQuerier) ListSmithProjections(context.Context, sqlcgen.ListSmithProjectionsParams) ([]sqlcgen.SmithProjection, error) {
	return []sqlcgen.SmithProjection{f.smithRow}, nil
}
func (f *fakeQuerier) LockPendingOutboxEvents(context.Context, int32) ([]sqlcgen.LockPendingOutboxEventsRow, error) {
	return nil, nil
}
func (f *fakeQuerier) MarkOutboxEventPublished(context.Context, int64) error { return nil }
func (f *fakeQuerier) MarkSmithDeactivated(context.Context, sqlcgen.MarkSmithDeactivatedParams) error {
	return nil
}
func (f *fakeQuerier) RescheduleOutboxEvent(context.Context, sqlcgen.RescheduleOutboxEventParams) error {
	return nil
}
func (f *fakeQuerier) UpdateCommission(context.Context, sqlcgen.UpdateCommissionParams) (int64, error) {
	return f.updateRows, nil
}
func (f *fakeQuerier) UpdateSmithAvailability(context.Context, sqlcgen.UpdateSmithAvailabilityParams) error {
	return nil
}
func (f *fakeQuerier) UpsertSmithOnboarded(context.Context, sqlcgen.UpsertSmithOnboardedParams) error {
	return nil
}
func (f *fakeQuerier) UpsertSmithProfile(context.Context, sqlcgen.UpsertSmithProfileParams) error {
	return nil
}

type fakeOutboxBatch struct {
	records     []OutboxRecord
	published   []int64
	rescheduled []int64
	committed   bool
}

func (b *fakeOutboxBatch) Records() []OutboxRecord { return b.records }
func (b *fakeOutboxBatch) MarkPublished(_ context.Context, id int64) error {
	b.published = append(b.published, id)
	return nil
}
func (b *fakeOutboxBatch) Reschedule(_ context.Context, id int64, _ time.Time, _ string) error {
	b.rescheduled = append(b.rescheduled, id)
	return nil
}
func (b *fakeOutboxBatch) Commit(context.Context) error   { b.committed = true; return nil }
func (b *fakeOutboxBatch) Rollback(context.Context) error { return nil }

type fakeOutboxStore struct{ batch *fakeOutboxBatch }

func (s *fakeOutboxStore) BeginBatch(context.Context, int) (OutboxBatch, error) {
	return s.batch, nil
}

type fakeRawPublisher struct{ err error }

func (p *fakeRawPublisher) PublishRaw(context.Context, string, string, string, string, []byte) error {
	return p.err
}

func TestRepositoriesAndOutboxRelay(t *testing.T) {
	cid, sid := uuid.New(), uuid.New()
	now := time.Now().UTC()
	fq := &fakeQuerier{
		commRow: sqlcgen.Commission{
			ID: cid, PatronID: uuid.New(), Title: "Narsil", ItemCategory: "blades", Priority: "royal",
			Status: "submitted", ReservationStatus: "none", QuotedAmount: pgtype.Int8{Int64: 100, Valid: true},
			QuotedCurrency: "silver_pieces", CreatedBy: uuid.New(), CreatedAt: now, UpdatedAt: now,
		},
		smithRow: sqlcgen.SmithProjection{
			IdentityID: sid, DisplayName: "Celebrimbor", Rank: "master", Availability: "available",
			Specialties: []string{"blades"}, Active: true, UpdatedAt: now,
		},
		updateRows:   1,
		processedRow: 1,
	}

	ctx := context.Background()
	crepo := &commissionRepo{q: fq}
	if err := crepo.Create(ctx, domain.Commission{ID: cid, RequiredMaterials: []domain.MaterialRequirement{{MaterialID: uuid.New(), Quantity: 1}}}); err != nil {
		t.Fatalf("Create: %v", err)
	}
	if err := crepo.Update(ctx, domain.Commission{ID: cid, RequiredMaterials: []domain.MaterialRequirement{{MaterialID: uuid.New(), Quantity: 2}}}); err != nil {
		t.Fatalf("Update: %v", err)
	}
	got, err := crepo.GetByID(ctx, cid)
	if err != nil || got.ID != cid || *got.QuotedAmount != 100 {
		t.Fatalf("GetByID: %+v err=%v", got, err)
	}
	if _, err := crepo.GetByReservationID(ctx, uuid.New()); err != nil {
		t.Fatalf("GetByReservationID: %v", err)
	}
	list, total, err := crepo.List(ctx, domain.CommissionFilter{Status: domain.StatusSubmitted, Limit: 10})
	if err != nil || total != 1 || len(list) != 1 {
		t.Fatalf("List: total=%d len=%d err=%v", total, len(list), err)
	}

	srepo := &smithProjectionRepo{q: fq}
	active := true
	_ = srepo.UpsertOnboarded(ctx, domain.SmithProjection{IdentityID: sid, Specialties: []domain.ItemCategory{domain.CategoryBlades}})
	_ = srepo.UpdateProfile(ctx, domain.SmithProjection{IdentityID: sid})
	_ = srepo.UpdateAvailability(ctx, sid, "forging", now)
	_ = srepo.MarkDeactivated(ctx, sid, now)
	if sp, err := srepo.GetByID(ctx, sid); err != nil || sp.DisplayName != "Celebrimbor" {
		t.Fatalf("GetByID smith: %+v err=%v", sp, err)
	}
	if sps, err := srepo.List(ctx, domain.SmithProjectionFilter{Active: &active}); err != nil || len(sps) != 1 {
		t.Fatalf("List smiths: len=%d err=%v", len(sps), err)
	}

	prepo := &processedEventsRepo{q: fq}
	if ins, err := prepo.MarkProcessed(ctx, uuid.New(), "subj"); err != nil || !ins {
		t.Fatalf("MarkProcessed: ins=%v err=%v", ins, err)
	}

	wrote := false
	ow := &outboxEventWriter{
		q:       fq,
		written: &wrote,
		encode: func(any) (EncodedEvent, error) {
			return EncodedEvent{EventID: uuid.New(), Subject: "forge.commissions.v1.submitted", Payload: []byte("ok")}, nil
		},
	}
	if err := ow.Enqueue(ctx, "ev"); err != nil || !wrote || fq.outboxCount != 1 {
		t.Fatalf("Enqueue: wrote=%v count=%d err=%v", wrote, fq.outboxCount, err)
	}

	// NotFound mapping
	fq.getErr = pgx.ErrNoRows
	if _, err := crepo.GetByID(ctx, cid); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("expected ErrNotFound, got %v", err)
	}
	if _, err := srepo.GetByID(ctx, sid); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("expected ErrNotFound smith, got %v", err)
	}

	// OutboxRelay publish success and retry reschedule
	batchOK := &fakeOutboxBatch{records: []OutboxRecord{{ID: 1, EventID: uuid.New(), Subject: "forge.commissions.v1.submitted"}}}
	relay := NewOutboxRelay(&fakeOutboxStore{batch: batchOK}, &fakeRawPublisher{}, OutboxRelayConfig{}, nil)
	relay.Notify()
	n, err := relay.ProcessBatch(ctx)
	if err != nil || n != 1 || len(batchOK.published) != 1 || !batchOK.committed {
		t.Fatalf("ProcessBatch ok: n=%d err=%v batch=%+v", n, err, batchOK)
	}

	batchFail := &fakeOutboxBatch{records: []OutboxRecord{{ID: 2, EventID: uuid.New(), Subject: "forge.commissions.v1.submitted", Attempts: 3}}}
	relayFail := NewOutboxRelay(&fakeOutboxStore{batch: batchFail}, &fakeRawPublisher{err: errors.New("nats down")}, OutboxRelayConfig{BaseBackoff: time.Second, MaxBackoff: 5 * time.Second}, nil)
	if _, err := relayFail.ProcessBatch(ctx); err != nil || len(batchFail.rescheduled) != 1 {
		t.Fatalf("ProcessBatch retry: err=%v batch=%+v", err, batchFail)
	}

	// Cover Run + drainAll + NotFound on Update/GetByReservationID + nil pg helpers
	fq.updateRows = 0
	if err := crepo.Update(ctx, domain.Commission{ID: cid}); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("expected ErrNotFound on 0 updated rows, got %v", err)
	}
	if _, err := crepo.GetByReservationID(ctx, uuid.New()); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("expected ErrNotFound on GetByReservationID, got %v", err)
	}
	if toPGInt8(nil).Valid || toPGBool(nil).Valid {
		t.Fatal("expected invalid pgtype for nil pointers")
	}

	emptyBatch := &fakeOutboxBatch{}
	runRelay := NewOutboxRelay(&fakeOutboxStore{batch: emptyBatch}, &fakeRawPublisher{}, OutboxRelayConfig{PollInterval: 10 * time.Millisecond}, nil)
	runCtx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		runRelay.Run(runCtx)
		close(done)
	}()
	runRelay.Notify()
	time.Sleep(25 * time.Millisecond)
	cancel()
	<-done
}
