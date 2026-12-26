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
	commRow          sqlcgen.Commission
	commRows         []sqlcgen.Commission
	commMats         []sqlcgen.CommissionMaterial
	batchMats        []sqlcgen.CommissionMaterial
	smithRow         sqlcgen.SmithProjection
	smithRows        []sqlcgen.SmithProjection
	getErr           error
	countErr         error
	listErr          error
	listMatsErr      error
	listBatchMatsErr error
	insertErr        error
	insertMatErr     error
	updateErr        error
	deleteMatsErr    error
	outboxErr        error
	processedErr     error
	smithListErr     error
	smithByIDsErr    error
	updateRows       int64
	processedRow     int64
	outboxCount      int
	listMatsCalls    int
	batchMatsCalls   int
	forUpdateCalls   int
	resForUpdCalls   int
}

func (f *fakeQuerier) CountCommissions(context.Context, sqlcgen.CountCommissionsParams) (int64, error) {
	if f.countErr != nil {
		return 0, f.countErr
	}
	if f.commRows != nil {
		return int64(len(f.commRows)), nil
	}
	return 1, nil
}
func (f *fakeQuerier) DeleteCommissionMaterials(context.Context, uuid.UUID) error {
	return f.deleteMatsErr
}
func (f *fakeQuerier) GetCommissionByID(context.Context, uuid.UUID) (sqlcgen.Commission, error) {
	return f.commRow, f.getErr
}
func (f *fakeQuerier) GetCommissionByIDForUpdate(context.Context, uuid.UUID) (sqlcgen.Commission, error) {
	f.forUpdateCalls++
	return f.commRow, f.getErr
}
func (f *fakeQuerier) GetCommissionByReservationID(context.Context, *uuid.UUID) (sqlcgen.Commission, error) {
	return f.commRow, f.getErr
}
func (f *fakeQuerier) GetCommissionByReservationIDForUpdate(context.Context, *uuid.UUID) (sqlcgen.Commission, error) {
	f.resForUpdCalls++
	return f.commRow, f.getErr
}
func (f *fakeQuerier) GetSmithProjectionByID(context.Context, uuid.UUID) (sqlcgen.SmithProjection, error) {
	return f.smithRow, f.getErr
}
func (f *fakeQuerier) InsertCommission(context.Context, sqlcgen.InsertCommissionParams) error {
	return f.insertErr
}
func (f *fakeQuerier) InsertCommissionMaterial(context.Context, sqlcgen.InsertCommissionMaterialParams) error {
	return f.insertMatErr
}
func (f *fakeQuerier) InsertOutboxEvent(context.Context, sqlcgen.InsertOutboxEventParams) error {
	if f.outboxErr != nil {
		return f.outboxErr
	}
	f.outboxCount++
	return nil
}
func (f *fakeQuerier) InsertProcessedEvent(context.Context, sqlcgen.InsertProcessedEventParams) (int64, error) {
	if f.processedErr != nil {
		return 0, f.processedErr
	}
	return f.processedRow, nil
}
func (f *fakeQuerier) ListCommissionMaterials(context.Context, uuid.UUID) ([]sqlcgen.CommissionMaterial, error) {
	f.listMatsCalls++
	if f.listMatsErr != nil {
		return nil, f.listMatsErr
	}
	if f.commMats != nil {
		return f.commMats, nil
	}
	return []sqlcgen.CommissionMaterial{{CommissionID: f.commRow.ID, MaterialID: uuid.New(), Quantity: 2}}, nil
}
func (f *fakeQuerier) ListCommissionMaterialsByCommissionIDs(context.Context, []uuid.UUID) ([]sqlcgen.CommissionMaterial, error) {
	f.batchMatsCalls++
	if f.listBatchMatsErr != nil {
		return nil, f.listBatchMatsErr
	}
	if f.batchMats != nil {
		return f.batchMats, nil
	}
	return []sqlcgen.CommissionMaterial{{CommissionID: f.commRow.ID, MaterialID: uuid.New(), Quantity: 2}}, nil
}
func (f *fakeQuerier) ListCommissions(context.Context, sqlcgen.ListCommissionsParams) ([]sqlcgen.Commission, error) {
	if f.listErr != nil {
		return nil, f.listErr
	}
	if f.commRows != nil {
		return f.commRows, nil
	}
	return []sqlcgen.Commission{f.commRow}, nil
}
func (f *fakeQuerier) ListSmithProjections(context.Context, sqlcgen.ListSmithProjectionsParams) ([]sqlcgen.SmithProjection, error) {
	if f.smithListErr != nil {
		return nil, f.smithListErr
	}
	if f.smithRows != nil {
		return f.smithRows, nil
	}
	return []sqlcgen.SmithProjection{f.smithRow}, nil
}
func (f *fakeQuerier) ListSmithProjectionsByIDs(context.Context, []uuid.UUID) ([]sqlcgen.SmithProjection, error) {
	if f.smithByIDsErr != nil {
		return nil, f.smithByIDsErr
	}
	if f.smithRows != nil {
		return f.smithRows, nil
	}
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
	if f.updateErr != nil {
		return 0, f.updateErr
	}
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
	records        []OutboxRecord
	published      []int64
	rescheduled    []int64
	committed      bool
	markPubErr     error
	rescheduleErr  error
	commitErr      error
}

func (b *fakeOutboxBatch) Records() []OutboxRecord { return b.records }
func (b *fakeOutboxBatch) MarkPublished(_ context.Context, id int64) error {
	if b.markPubErr != nil {
		return b.markPubErr
	}
	b.published = append(b.published, id)
	return nil
}
func (b *fakeOutboxBatch) Reschedule(_ context.Context, id int64, _ time.Time, _ string) error {
	if b.rescheduleErr != nil {
		return b.rescheduleErr
	}
	b.rescheduled = append(b.rescheduled, id)
	return nil
}
func (b *fakeOutboxBatch) Commit(context.Context) error {
	if b.commitErr != nil {
		return b.commitErr
	}
	b.committed = true
	return nil
}
func (b *fakeOutboxBatch) Rollback(context.Context) error { return nil }

type fakeOutboxStore struct {
	batch *fakeOutboxBatch
	err   error
}

func (s *fakeOutboxStore) BeginBatch(context.Context, int) (OutboxBatch, error) {
	if s.err != nil {
		return nil, s.err
	}
	return s.batch, nil
}

type fakeRawPublisher struct{ err error }

func (p *fakeRawPublisher) PublishRaw(context.Context, string, string, string, string, []byte) error {
	return p.err
}

func TestRepositoriesBatchingForUpdateAndErrors(t *testing.T) {
	cid1, cid2, sid1, sid2, mid := uuid.New(), uuid.New(), uuid.New(), uuid.New(), uuid.New()
	now := time.Now().UTC()
	row1 := sqlcgen.Commission{
		ID: cid1, PatronID: uuid.New(), Title: "Narsil", ItemCategory: "blades", Priority: "royal",
		Status: "submitted", ReservationStatus: "none", QuotedAmount: pgtype.Int8{Int64: 100, Valid: true},
		QuotedCurrency: "silver_pieces", CreatedBy: uuid.New(), CreatedAt: now, UpdatedAt: now,
	}
	row2 := sqlcgen.Commission{
		ID: cid2, PatronID: uuid.New(), Title: "Glamdring", ItemCategory: "blades", Priority: "urgent",
		Status: "approved", ReservationStatus: "reserved", QuotedCurrency: "silver_pieces",
		CreatedBy: uuid.New(), CreatedAt: now, UpdatedAt: now,
	}
	fq := &fakeQuerier{
		commRow:  row1,
		commRows: []sqlcgen.Commission{row1, row2},
		batchMats: []sqlcgen.CommissionMaterial{
			{CommissionID: cid1, MaterialID: mid, Quantity: 3},
		},
		smithRow: sqlcgen.SmithProjection{
			IdentityID: sid1, DisplayName: "Celebrimbor", Rank: "master", Availability: "available",
			Specialties: []string{"blades"}, Active: true, UpdatedAt: now,
		},
		smithRows: []sqlcgen.SmithProjection{
			{IdentityID: sid1, DisplayName: "Celebrimbor", Rank: "master", Availability: "available", Specialties: []string{"blades"}, Active: true, UpdatedAt: now},
			{IdentityID: sid2, DisplayName: "Telchar", Rank: "master", Availability: "forging", Specialties: []string{"armor"}, Active: true, UpdatedAt: now},
		},
		updateRows:   1,
		processedRow: 1,
	}

	// Constructors compile and return non-nil repositories
	if NewCommissionRepo(nil) == nil || NewSmithProjectionRepo(nil) == nil || NewUnitOfWork(nil, nil, nil) == nil || NewOutboxStore(nil) == nil {
		t.Fatal("expected non-nil repository constructors")
	}

	ctx := context.Background()
	crepo := &commissionRepo{q: fq}
	if err := crepo.Create(ctx, domain.Commission{ID: cid1, RequiredMaterials: []domain.MaterialRequirement{{MaterialID: mid, Quantity: 1}}}); err != nil {
		t.Fatalf("Create: %v", err)
	}
	if err := crepo.Update(ctx, domain.Commission{ID: cid1, RequiredMaterials: []domain.MaterialRequirement{{MaterialID: mid, Quantity: 2}}}); err != nil {
		t.Fatalf("Update: %v", err)
	}
	got, err := crepo.GetByID(ctx, cid1)
	if err != nil || got.ID != cid1 || *got.QuotedAmount != 100 {
		t.Fatalf("GetByID: %+v err=%v", got, err)
	}
	if gotU, err := crepo.GetByIDForUpdate(ctx, cid1); err != nil || gotU.ID != cid1 || fq.forUpdateCalls != 1 {
		t.Fatalf("GetByIDForUpdate: %+v err=%v calls=%d", gotU, err, fq.forUpdateCalls)
	}
	if _, err := crepo.GetByReservationID(ctx, uuid.New()); err != nil {
		t.Fatalf("GetByReservationID: %v", err)
	}
	if _, err := crepo.GetByReservationIDForUpdate(ctx, uuid.New()); err != nil || fq.resForUpdCalls != 1 {
		t.Fatalf("GetByReservationIDForUpdate: err=%v calls=%d", err, fq.resForUpdCalls)
	}

	// Batch List: 1 batch materials call, 0 per-row ListCommissionMaterials calls!
	fq.listMatsCalls = 0
	fq.batchMatsCalls = 0
	list, total, err := crepo.List(ctx, domain.CommissionFilter{Status: domain.StatusSubmitted, Limit: 10})
	if err != nil || total != 2 || len(list) != 2 {
		t.Fatalf("List: total=%d len=%d err=%v", total, len(list), err)
	}
	if fq.batchMatsCalls != 1 || fq.listMatsCalls != 0 {
		t.Fatalf("expected 1 batched materials query and 0 per-row queries, got batch=%d perRow=%d", fq.batchMatsCalls, fq.listMatsCalls)
	}
	if len(list[0].RequiredMaterials) != 1 || list[0].RequiredMaterials[0].Quantity != 3 {
		t.Fatalf("expected 1 material on row1, got %+v", list[0].RequiredMaterials)
	}
	if list[1].RequiredMaterials == nil || len(list[1].RequiredMaterials) != 0 {
		t.Fatalf("expected non-nil empty material slice on row2, got %+v", list[1].RequiredMaterials)
	}

	// Empty List short-circuits without hitting batch materials query
	fq.commRows = []sqlcgen.Commission{}
	fq.batchMatsCalls = 0
	emptyList, emptyTotal, err := crepo.List(ctx, domain.CommissionFilter{Limit: 10})
	if err != nil || emptyTotal != 0 || len(emptyList) != 0 || fq.batchMatsCalls != 0 {
		t.Fatalf("empty List: total=%d len=%d batchCalls=%d err=%v", emptyTotal, len(emptyList), fq.batchMatsCalls, err)
	}
	fq.commRows = []sqlcgen.Commission{row1}

	// SmithProjectionRepo CRUD & GetByIDs batching
	srepo := &smithProjectionRepo{q: fq}
	active := true
	_ = srepo.UpsertOnboarded(ctx, domain.SmithProjection{IdentityID: sid1, Specialties: []domain.ItemCategory{domain.CategoryBlades}})
	_ = srepo.UpdateProfile(ctx, domain.SmithProjection{IdentityID: sid1})
	_ = srepo.UpdateAvailability(ctx, sid1, "forging", now)
	_ = srepo.MarkDeactivated(ctx, sid1, now)
	if sp, err := srepo.GetByID(ctx, sid1); err != nil || sp.DisplayName != "Celebrimbor" {
		t.Fatalf("GetByID smith: %+v err=%v", sp, err)
	}
	if emptyMap, err := srepo.GetByIDs(ctx, nil); err != nil || len(emptyMap) != 0 {
		t.Fatalf("GetByIDs empty: %+v err=%v", emptyMap, err)
	}
	byID, err := srepo.GetByIDs(ctx, []uuid.UUID{sid1, sid2})
	if err != nil || len(byID) != 2 || byID[sid2].DisplayName != "Telchar" {
		t.Fatalf("GetByIDs: %+v err=%v", byID, err)
	}
	if sps, err := srepo.List(ctx, domain.SmithProjectionFilter{Active: &active}); err != nil || len(sps) != 2 {
		t.Fatalf("List smiths: len=%d err=%v", len(sps), err)
	}

	// ProcessedEventsRepo & outboxEventWriter
	prepo := &processedEventsRepo{q: fq}
	if ins, err := prepo.MarkProcessed(ctx, uuid.New(), "subj"); err != nil || !ins {
		t.Fatalf("MarkProcessed: ins=%v err=%v", ins, err)
	}
	fq.processedRow = 0
	if ins, err := prepo.MarkProcessed(ctx, uuid.New(), "subj"); err != nil || ins {
		t.Fatalf("MarkProcessed duplicate: ins=%v err=%v", ins, err)
	}

	wrote := false
	ow := &outboxEventWriter{
		q:       fq,
		written: &wrote,
		encode: func(domain.DomainEvent) (EncodedEvent, error) {
			return EncodedEvent{EventID: uuid.New(), Subject: "forge.commissions.v1.submitted", Payload: []byte("ok")}, nil
		},
	}
	if err := ow.Enqueue(ctx, domain.CommissionSubmittedEvent{}); err != nil || !wrote || fq.outboxCount != 1 {
		t.Fatalf("Enqueue: wrote=%v count=%d err=%v", wrote, fq.outboxCount, err)
	}

	// Error branches across repos
	dbErr := errors.New("db error")
	fq.getErr = pgx.ErrNoRows
	for name, err := range map[string]error{
		"GetByID not found":                 func() error { _, e := crepo.GetByID(ctx, cid1); return e }(),
		"GetByIDForUpdate not found":        func() error { _, e := crepo.GetByIDForUpdate(ctx, cid1); return e }(),
		"GetByReservationID not found":      func() error { _, e := crepo.GetByReservationID(ctx, uuid.New()); return e }(),
		"GetByReservationIDForUpdate nf":    func() error { _, e := crepo.GetByReservationIDForUpdate(ctx, uuid.New()); return e }(),
		"Smith GetByID not found":           func() error { _, e := srepo.GetByID(ctx, sid1); return e }(),
	} {
		if !errors.Is(err, domain.ErrNotFound) {
			t.Fatalf("%s: expected ErrNotFound, got %v", name, err)
		}
	}

	fq.getErr = dbErr
	if _, err := crepo.GetByID(ctx, cid1); err == nil {
		t.Fatal("expected db error on GetByID")
	}
	if _, err := crepo.GetByIDForUpdate(ctx, cid1); err == nil {
		t.Fatal("expected db error on GetByIDForUpdate")
	}
	if _, err := crepo.GetByReservationID(ctx, uuid.New()); err == nil {
		t.Fatal("expected db error on GetByReservationID")
	}
	if _, err := crepo.GetByReservationIDForUpdate(ctx, uuid.New()); err == nil {
		t.Fatal("expected db error on GetByReservationIDForUpdate")
	}
	if _, err := srepo.GetByID(ctx, sid1); err == nil {
		t.Fatal("expected db error on Smith GetByID")
	}
	fq.getErr = nil

	fq.insertErr = dbErr
	if err := crepo.Create(ctx, domain.Commission{ID: cid1}); err == nil {
		t.Fatal("expected insert error")
	}
	fq.insertErr = nil
	fq.insertMatErr = dbErr
	if err := crepo.Create(ctx, domain.Commission{ID: cid1, RequiredMaterials: []domain.MaterialRequirement{{MaterialID: mid, Quantity: 1}}}); err == nil {
		t.Fatal("expected insert material error")
	}
	if err := crepo.Update(ctx, domain.Commission{ID: cid1, RequiredMaterials: []domain.MaterialRequirement{{MaterialID: mid, Quantity: 1}}}); err == nil {
		t.Fatal("expected update insert material error")
	}
	fq.insertMatErr = nil
	fq.deleteMatsErr = dbErr
	if err := crepo.Update(ctx, domain.Commission{ID: cid1}); err == nil {
		t.Fatal("expected delete materials error")
	}
	fq.deleteMatsErr = nil
	fq.updateErr = dbErr
	if err := crepo.Update(ctx, domain.Commission{ID: cid1}); err == nil {
		t.Fatal("expected update error")
	}
	fq.updateErr = nil
	fq.updateRows = 0
	if err := crepo.Update(ctx, domain.Commission{ID: cid1}); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("expected ErrNotFound on 0 updated rows, got %v", err)
	}
	fq.countErr = dbErr
	if _, _, err := crepo.List(ctx, domain.CommissionFilter{}); err == nil {
		t.Fatal("expected count error")
	}
	fq.countErr = nil
	fq.listErr = dbErr
	if _, _, err := crepo.List(ctx, domain.CommissionFilter{}); err == nil {
		t.Fatal("expected list error")
	}
	fq.listErr = nil
	fq.listBatchMatsErr = dbErr
	if _, _, err := crepo.List(ctx, domain.CommissionFilter{}); err == nil {
		t.Fatal("expected batch materials error")
	}
	fq.listBatchMatsErr = nil
	fq.listMatsErr = dbErr
	if _, err := crepo.GetByID(ctx, cid1); err == nil {
		t.Fatal("expected hydrate materials error")
	}
	fq.listMatsErr = nil
	fq.smithListErr = dbErr
	if _, err := srepo.List(ctx, domain.SmithProjectionFilter{}); err == nil {
		t.Fatal("expected smith list error")
	}
	fq.smithListErr = nil
	fq.smithByIDsErr = dbErr
	if _, err := srepo.GetByIDs(ctx, []uuid.UUID{sid1}); err == nil {
		t.Fatal("expected smith GetByIDs error")
	}
	fq.smithByIDsErr = nil
	fq.processedErr = dbErr
	if _, err := prepo.MarkProcessed(ctx, uuid.New(), "s"); err == nil {
		t.Fatal("expected MarkProcessed error")
	}
	fq.processedErr = nil
	fq.outboxErr = dbErr
	if err := ow.Enqueue(ctx, domain.CommissionSubmittedEvent{}); err == nil {
		t.Fatal("expected outbox insert error")
	}
	fq.outboxErr = nil
	owBadEnc := &outboxEventWriter{
		q:       fq,
		written: &wrote,
		encode:  func(domain.DomainEvent) (EncodedEvent, error) { return EncodedEvent{}, errors.New("encode fail") },
	}
	if err := owBadEnc.Enqueue(ctx, domain.CommissionSubmittedEvent{}); err == nil {
		t.Fatal("expected outbox encode error")
	}
	if toPGInt8(nil).Valid || toPGBool(nil).Valid {
		t.Fatal("expected invalid pgtype for nil pointers")
	}
}

func TestOutboxRelayLifecycleAndErrors(t *testing.T) {
	ctx := context.Background()

	// Publish success
	batchOK := &fakeOutboxBatch{records: []OutboxRecord{{ID: 1, EventID: uuid.New(), Subject: "forge.commissions.v1.submitted"}}}
	relay := NewOutboxRelay(&fakeOutboxStore{batch: batchOK}, &fakeRawPublisher{}, OutboxRelayConfig{}, nil)
	relay.Notify()
	relay.Notify() // cover non-blocking default branch
	n, err := relay.ProcessBatch(ctx)
	if err != nil || n != 1 || len(batchOK.published) != 1 || !batchOK.committed {
		t.Fatalf("ProcessBatch ok: n=%d err=%v batch=%+v", n, err, batchOK)
	}

	// Publish failure -> reschedule with capped exponential backoff
	batchFail := &fakeOutboxBatch{records: []OutboxRecord{{ID: 2, EventID: uuid.New(), Subject: "forge.commissions.v1.submitted", Attempts: 10}}}
	relayFail := NewOutboxRelay(&fakeOutboxStore{batch: batchFail}, &fakeRawPublisher{err: errors.New("nats down")}, OutboxRelayConfig{BaseBackoff: time.Second, MaxBackoff: 5 * time.Second}, nil)
	if _, err := relayFail.ProcessBatch(ctx); err != nil || len(batchFail.rescheduled) != 1 {
		t.Fatalf("ProcessBatch retry: err=%v batch=%+v", err, batchFail)
	}
	if got := relayFail.backoff(10); got != 5*time.Second {
		t.Fatalf("expected capped backoff 5s, got %v", got)
	}

	// Error branches: BeginBatch, Reschedule, MarkPublished, Commit
	if _, err := NewOutboxRelay(&fakeOutboxStore{err: errors.New("begin fail")}, &fakeRawPublisher{}, OutboxRelayConfig{}, nil).ProcessBatch(ctx); err == nil {
		t.Fatal("expected BeginBatch error")
	}
	if _, err := NewOutboxRelay(&fakeOutboxStore{batch: &fakeOutboxBatch{
		records:       []OutboxRecord{{ID: 1, EventID: uuid.New()}},
		rescheduleErr: errors.New("reschedule fail"),
	}}, &fakeRawPublisher{err: errors.New("pub fail")}, OutboxRelayConfig{}, nil).ProcessBatch(ctx); err == nil {
		t.Fatal("expected Reschedule error")
	}
	if _, err := NewOutboxRelay(&fakeOutboxStore{batch: &fakeOutboxBatch{
		records:    []OutboxRecord{{ID: 1, EventID: uuid.New()}},
		markPubErr: errors.New("mark fail"),
	}}, &fakeRawPublisher{}, OutboxRelayConfig{}, nil).ProcessBatch(ctx); err == nil {
		t.Fatal("expected MarkPublished error")
	}
	if _, err := NewOutboxRelay(&fakeOutboxStore{batch: &fakeOutboxBatch{
		records:   []OutboxRecord{{ID: 1, EventID: uuid.New()}},
		commitErr: errors.New("commit fail"),
	}}, &fakeRawPublisher{}, OutboxRelayConfig{}, nil).ProcessBatch(ctx); err == nil {
		t.Fatal("expected Commit error")
	}

	// Run + drainAll error branch + clean shutdown
	errRelay := NewOutboxRelay(&fakeOutboxStore{err: errors.New("transient db")}, &fakeRawPublisher{}, OutboxRelayConfig{PollInterval: 10 * time.Millisecond}, nil)
	runCtx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		errRelay.Run(runCtx)
		close(done)
	}()
	errRelay.Notify()
	time.Sleep(25 * time.Millisecond)
	cancel()
	<-done
}
