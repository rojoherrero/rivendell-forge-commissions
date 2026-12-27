package app

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"
	"github.com/rojoherrero/rivendell-forge-commissions/internal/domain"
)

type fixedClock struct{ t time.Time }

func (c fixedClock) Now() time.Time { return c.t }

type fakeRepos struct {
	commissions           map[uuid.UUID]domain.Commission
	smiths                map[uuid.UUID]domain.SmithProjection
	processed             map[uuid.UUID]bool
	outbox                []domain.DomainEvent
	failCreate            bool
	failUpdate            bool
	failOutbox            bool
	failMarkProcessed     bool
	lastListFilter        domain.CommissionFilter
	onGetByIDForUpdate    func(c domain.Commission) domain.Commission
	getByIDForUpdateCalls int
	getByResForUpdCalls   int
	smithGetByIDCalls     int
	smithGetByIDsCalls    int
	withinTxCalls         int
}

func newFakeRepos() *fakeRepos {
	return &fakeRepos{
		commissions: map[uuid.UUID]domain.Commission{},
		smiths:      map[uuid.UUID]domain.SmithProjection{},
		processed:   map[uuid.UUID]bool{},
	}
}

func (f *fakeRepos) Create(_ context.Context, c domain.Commission) error {
	if f.failCreate {
		return errors.New("db create failed")
	}
	f.commissions[c.ID] = c
	return nil
}

func (f *fakeRepos) GetByID(_ context.Context, id uuid.UUID) (domain.Commission, error) {
	c, ok := f.commissions[id]
	if !ok {
		return domain.Commission{}, domain.ErrNotFound
	}
	return c, nil
}

func (f *fakeRepos) GetByIDForUpdate(ctx context.Context, id uuid.UUID) (domain.Commission, error) {
	f.getByIDForUpdateCalls++
	c, err := f.GetByID(ctx, id)
	if err != nil {
		return domain.Commission{}, err
	}
	if f.onGetByIDForUpdate != nil {
		c = f.onGetByIDForUpdate(c)
	}
	return c, nil
}

func (f *fakeRepos) GetByReservationID(_ context.Context, resID uuid.UUID) (domain.Commission, error) {
	for _, c := range f.commissions {
		if c.ReservationID != nil && *c.ReservationID == resID {
			return c, nil
		}
	}
	return domain.Commission{}, domain.ErrNotFound
}

func (f *fakeRepos) GetByReservationIDForUpdate(ctx context.Context, resID uuid.UUID) (domain.Commission, error) {
	f.getByResForUpdCalls++
	return f.GetByReservationID(ctx, resID)
}

func (f *fakeRepos) List(_ context.Context, filter domain.CommissionFilter) ([]domain.Commission, int, error) {
	f.lastListFilter = filter
	var out []domain.Commission
	for _, c := range f.commissions {
		if filter.PatronID != nil && c.PatronID != *filter.PatronID {
			continue
		}
		if filter.Status != "" && c.Status != filter.Status {
			continue
		}
		out = append(out, c)
	}
	return out, len(out), nil
}

func (f *fakeRepos) Update(_ context.Context, c domain.Commission) error {
	if f.failUpdate {
		return errors.New("db update failed")
	}
	f.commissions[c.ID] = c
	return nil
}

func (f *fakeRepos) UpsertOnboarded(_ context.Context, p domain.SmithProjection) error {
	f.smiths[p.IdentityID] = p
	return nil
}

func (f *fakeRepos) UpdateProfile(_ context.Context, p domain.SmithProjection) error {
	existing := f.smiths[p.IdentityID]
	existing.IdentityID = p.IdentityID
	existing.DisplayName = p.DisplayName
	existing.Rank = p.Rank
	existing.Specialties = p.Specialties
	existing.Bio = p.Bio
	existing.Active = true
	existing.UpdatedAt = p.UpdatedAt
	f.smiths[p.IdentityID] = existing
	return nil
}

func (f *fakeRepos) UpdateAvailability(_ context.Context, id uuid.UUID, av string, at time.Time) error {
	sp := f.smiths[id]
	sp.Availability = av
	sp.UpdatedAt = at
	f.smiths[id] = sp
	return nil
}

func (f *fakeRepos) MarkDeactivated(_ context.Context, id uuid.UUID, at time.Time) error {
	sp := f.smiths[id]
	sp.Active = false
	sp.Availability = "unavailable"
	sp.UpdatedAt = at
	f.smiths[id] = sp
	return nil
}

func (f *fakeRepos) GetByIDSmith(id uuid.UUID) (domain.SmithProjection, error) {
	f.smithGetByIDCalls++
	sp, ok := f.smiths[id]
	if !ok {
		return domain.SmithProjection{}, domain.ErrNotFound
	}
	return sp, nil
}

func (f *fakeRepos) GetByIDsSmith(ids []uuid.UUID) (map[uuid.UUID]domain.SmithProjection, error) {
	f.smithGetByIDsCalls++
	out := make(map[uuid.UUID]domain.SmithProjection, len(ids))
	for _, id := range ids {
		if sp, ok := f.smiths[id]; ok {
			out[id] = sp
		}
	}
	return out, nil
}

func (f *fakeRepos) ListSmiths(_ domain.SmithProjectionFilter) ([]domain.SmithProjection, error) {
	var out []domain.SmithProjection
	for _, sp := range f.smiths {
		out = append(out, sp)
	}
	return out, nil
}

type fakeSmithAdapter struct{ r *fakeRepos }

func (a fakeSmithAdapter) UpsertOnboarded(ctx context.Context, p domain.SmithProjection) error {
	return a.r.UpsertOnboarded(ctx, p)
}
func (a fakeSmithAdapter) UpdateProfile(ctx context.Context, p domain.SmithProjection) error {
	return a.r.UpdateProfile(ctx, p)
}
func (a fakeSmithAdapter) UpdateAvailability(ctx context.Context, id uuid.UUID, av string, at time.Time) error {
	return a.r.UpdateAvailability(ctx, id, av, at)
}
func (a fakeSmithAdapter) MarkDeactivated(ctx context.Context, id uuid.UUID, at time.Time) error {
	return a.r.MarkDeactivated(ctx, id, at)
}
func (a fakeSmithAdapter) GetByID(_ context.Context, id uuid.UUID) (domain.SmithProjection, error) {
	return a.r.GetByIDSmith(id)
}
func (a fakeSmithAdapter) GetByIDs(_ context.Context, ids []uuid.UUID) (map[uuid.UUID]domain.SmithProjection, error) {
	return a.r.GetByIDsSmith(ids)
}
func (a fakeSmithAdapter) List(_ context.Context, f domain.SmithProjectionFilter) ([]domain.SmithProjection, error) {
	return a.r.ListSmiths(f)
}

func (f *fakeRepos) MarkProcessed(_ context.Context, eventID uuid.UUID, _ string) (bool, error) {
	if f.failMarkProcessed {
		return false, errors.New("mark processed failed")
	}
	if f.processed[eventID] {
		return false, nil
	}
	f.processed[eventID] = true
	return true, nil
}

func (f *fakeRepos) Enqueue(_ context.Context, ev domain.DomainEvent) error {
	if f.failOutbox {
		return errors.New("outbox enqueue failed")
	}
	f.outbox = append(f.outbox, ev)
	return nil
}

func (f *fakeRepos) WithinTx(ctx context.Context, fn func(context.Context, TxRepositories) error) error {
	f.withinTxCalls++
	return fn(ctx, TxRepositories{
		Commissions:     f,
		Smiths:          fakeSmithAdapter{r: f},
		ProcessedEvents: f,
		Outbox:          f,
	})
}

type fakeMaterialsClient struct {
	reserveKeys           []string
	consumedIDs           []uuid.UUID
	releasedIDs           []uuid.UUID
	lastReleaseReason     string
	lastCheckMaterials    []domain.MaterialRequirement
	reserveAlreadyExisted bool
	reserveErr            error
	consumeErr            error
	checkResp             MaterialsAvailabilityResult
	checkCalled           int
	releaseErr            error
	lastReleaseCtxErr     error
	onReserve             func()
}

func (m *fakeMaterialsClient) CheckAvailability(_ context.Context, items []domain.MaterialRequirement) (MaterialsAvailabilityResult, error) {
	m.checkCalled++
	m.lastCheckMaterials = items
	return m.checkResp, nil
}

func (m *fakeMaterialsClient) ReserveMaterials(_ context.Context, key string, _ uuid.UUID, _ []domain.MaterialRequirement, _ int64, _ string) (ReserveMaterialsResult, error) {
	if m.onReserve != nil {
		m.onReserve()
	}
	if m.reserveErr != nil {
		return ReserveMaterialsResult{}, m.reserveErr
	}
	m.reserveKeys = append(m.reserveKeys, key)
	return ReserveMaterialsResult{
		ReservationID:  uuid.New(),
		ReservationKey: key,
		Status:         domain.ReservationReserved,
		AlreadyExisted: m.reserveAlreadyExisted,
	}, nil
}

func (m *fakeMaterialsClient) ConsumeReservation(_ context.Context, id uuid.UUID, _ string) error {
	if m.consumeErr != nil {
		return m.consumeErr
	}
	m.consumedIDs = append(m.consumedIDs, id)
	return nil
}

func (m *fakeMaterialsClient) ReleaseReservation(ctx context.Context, id uuid.UUID, reason string) error {
	m.lastReleaseCtxErr = ctx.Err()
	m.lastReleaseReason = reason
	m.releasedIDs = append(m.releasedIDs, id)
	return m.releaseErr
}
