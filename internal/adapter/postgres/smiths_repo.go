package postgres

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/rojoherrero/rivendell-forge-commissions/internal/adapter/postgres/sqlcgen"
	"github.com/rojoherrero/rivendell-forge-commissions/internal/app"
	"github.com/rojoherrero/rivendell-forge-commissions/internal/domain"
)

type smithProjectionRepo struct {
	q sqlcgen.Querier
}

// NewSmithProjectionRepo returns a SmithProjectionRepository backed by db (e.g., *pgxpool.Pool).
func NewSmithProjectionRepo(db sqlcgen.DBTX) app.SmithProjectionRepository {
	return &smithProjectionRepo{q: sqlcgen.New(db)}
}

func (r *smithProjectionRepo) UpsertOnboarded(ctx context.Context, p domain.SmithProjection) error {
	return r.q.UpsertSmithOnboarded(ctx, sqlcgen.UpsertSmithOnboardedParams{
		IdentityID:   p.IdentityID,
		DisplayName:  p.DisplayName,
		Rank:         p.Rank,
		Availability: p.Availability,
		Specialties:  categoriesToStrings(p.Specialties),
		UpdatedAt:    p.UpdatedAt,
	})
}

func (r *smithProjectionRepo) UpdateProfile(ctx context.Context, p domain.SmithProjection) error {
	return r.q.UpsertSmithProfile(ctx, sqlcgen.UpsertSmithProfileParams{
		IdentityID:  p.IdentityID,
		DisplayName: p.DisplayName,
		Rank:        p.Rank,
		Specialties: categoriesToStrings(p.Specialties),
		Bio:         p.Bio,
		UpdatedAt:   p.UpdatedAt,
	})
}

func (r *smithProjectionRepo) UpdateAvailability(ctx context.Context, identityID uuid.UUID, availability string, updatedAt time.Time) error {
	return r.q.UpdateSmithAvailability(ctx, sqlcgen.UpdateSmithAvailabilityParams{
		IdentityID:   identityID,
		Availability: availability,
		UpdatedAt:    updatedAt,
	})
}

func (r *smithProjectionRepo) MarkDeactivated(ctx context.Context, identityID uuid.UUID, updatedAt time.Time) error {
	return r.q.MarkSmithDeactivated(ctx, sqlcgen.MarkSmithDeactivatedParams{
		IdentityID: identityID,
		UpdatedAt:  updatedAt,
	})
}

func (r *smithProjectionRepo) GetByID(ctx context.Context, identityID uuid.UUID) (domain.SmithProjection, error) {
	row, err := r.q.GetSmithProjectionByID(ctx, identityID)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return domain.SmithProjection{}, domain.ErrNotFound
		}
		return domain.SmithProjection{}, fmt.Errorf("get smith projection: %w", err)
	}
	return mapSmithProjectionRow(row), nil
}

func (r *smithProjectionRepo) GetByIDs(ctx context.Context, ids []uuid.UUID) (map[uuid.UUID]domain.SmithProjection, error) {
	out := make(map[uuid.UUID]domain.SmithProjection, len(ids))
	if len(ids) == 0 {
		return out, nil
	}
	rows, err := r.q.ListSmithProjectionsByIDs(ctx, ids)
	if err != nil {
		return nil, fmt.Errorf("list smith projections by ids: %w", err)
	}
	for _, row := range rows {
		out[row.IdentityID] = mapSmithProjectionRow(row)
	}
	return out, nil
}

func (r *smithProjectionRepo) List(ctx context.Context, filter domain.SmithProjectionFilter) ([]domain.SmithProjection, error) {
	rows, err := r.q.ListSmithProjections(ctx, sqlcgen.ListSmithProjectionsParams{
		Active:       toPGBool(filter.Active),
		Availability: toPGText(filter.Availability),
		Rank:         toPGText(filter.Rank),
		Specialty:    toPGText(string(filter.Specialty)),
	})
	if err != nil {
		return nil, fmt.Errorf("list smith projections: %w", err)
	}
	out := make([]domain.SmithProjection, 0, len(rows))
	for _, row := range rows {
		out = append(out, mapSmithProjectionRow(row))
	}
	return out, nil
}

type processedEventsRepo struct {
	q sqlcgen.Querier
}

func (r *processedEventsRepo) MarkProcessed(ctx context.Context, eventID uuid.UUID, subject string) (bool, error) {
	rows, err := r.q.InsertProcessedEvent(ctx, sqlcgen.InsertProcessedEventParams{
		EventID: eventID,
		Subject: subject,
	})
	if err != nil {
		return false, fmt.Errorf("insert processed event: %w", err)
	}
	return rows > 0, nil
}

func mapSmithProjectionRow(row sqlcgen.SmithProjection) domain.SmithProjection {
	specs := make([]domain.ItemCategory, 0, len(row.Specialties))
	for _, s := range row.Specialties {
		specs = append(specs, domain.ItemCategory(s))
	}
	return domain.SmithProjection{
		IdentityID:   row.IdentityID,
		DisplayName:  row.DisplayName,
		Rank:         row.Rank,
		Availability: row.Availability,
		Specialties:  specs,
		Bio:          row.Bio,
		Active:       row.Active,
		UpdatedAt:    row.UpdatedAt,
	}
}

func categoriesToStrings(cats []domain.ItemCategory) []string {
	out := make([]string, 0, len(cats))
	for _, c := range cats {
		out = append(out, string(c))
	}
	return out
}
