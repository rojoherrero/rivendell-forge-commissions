package postgres

import (
	"context"
	"errors"
	"fmt"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/rojoherrero/rivendell-forge-commissions/internal/adapter/postgres/sqlcgen"
	"github.com/rojoherrero/rivendell-forge-commissions/internal/app"
	"github.com/rojoherrero/rivendell-forge-commissions/internal/domain"
)

type commissionRepo struct {
	q sqlcgen.Querier
}

// NewCommissionRepo returns a read/write CommissionRepository backed by db (e.g., *pgxpool.Pool).
func NewCommissionRepo(db sqlcgen.DBTX) app.CommissionRepository {
	return &commissionRepo{q: sqlcgen.New(db)}
}

func (r *commissionRepo) Create(ctx context.Context, c domain.Commission) error {
	err := r.q.InsertCommission(ctx, sqlcgen.InsertCommissionParams{
		ID:                   c.ID,
		PatronID:             c.PatronID,
		Title:                c.Title,
		Description:          c.Description,
		ItemCategory:         string(c.ItemCategory),
		Priority:             string(c.Priority),
		Status:               string(c.Status),
		AssignedSmithID:      c.AssignedSmithID,
		ReservationID:        c.ReservationID,
		ReservationKey:       c.ReservationKey,
		ReservationAttempt:   int32(c.ReservationAttempt),
		ReservationStatus:    string(c.ReservationStatus),
		ReservationExpiresAt: c.ReservationExpiresAt,
		QuotedAmount:         toPGInt8(c.QuotedAmount),
		QuotedCurrency:       c.QuotedCurrency,
		QuotedAt:             c.QuotedAt,
		ApprovedBy:           c.ApprovedBy,
		ApprovedAt:           c.ApprovedAt,
		StartedAt:            c.StartedAt,
		CompletedAt:          c.CompletedAt,
		CancelledAt:          c.CancelledAt,
		CancellationReason:   c.CancellationReason,
		CompletionNotes:      c.CompletionNotes,
		CreatedBy:            c.CreatedBy,
		CreatedAt:            c.CreatedAt,
		UpdatedAt:            c.UpdatedAt,
	})
	if err != nil {
		return fmt.Errorf("insert commission: %w", err)
	}
	for _, m := range c.RequiredMaterials {
		if err := r.q.InsertCommissionMaterial(ctx, sqlcgen.InsertCommissionMaterialParams{
			CommissionID: c.ID,
			MaterialID:   m.MaterialID,
			Quantity:     m.Quantity,
		}); err != nil {
			return fmt.Errorf("insert commission material: %w", err)
		}
	}
	return nil
}

func (r *commissionRepo) Update(ctx context.Context, c domain.Commission) error {
	rows, err := r.q.UpdateCommission(ctx, sqlcgen.UpdateCommissionParams{
		ID:                   c.ID,
		Status:               string(c.Status),
		AssignedSmithID:      c.AssignedSmithID,
		ReservationID:        c.ReservationID,
		ReservationKey:       c.ReservationKey,
		ReservationAttempt:   int32(c.ReservationAttempt),
		ReservationStatus:    string(c.ReservationStatus),
		ReservationExpiresAt: c.ReservationExpiresAt,
		QuotedAmount:         toPGInt8(c.QuotedAmount),
		QuotedCurrency:       c.QuotedCurrency,
		QuotedAt:             c.QuotedAt,
		ApprovedBy:           c.ApprovedBy,
		ApprovedAt:           c.ApprovedAt,
		StartedAt:            c.StartedAt,
		CompletedAt:          c.CompletedAt,
		CancelledAt:          c.CancelledAt,
		CancellationReason:   c.CancellationReason,
		CompletionNotes:      c.CompletionNotes,
		UpdatedAt:            c.UpdatedAt,
	})
	if err != nil {
		return fmt.Errorf("update commission: %w", err)
	}
	if rows == 0 {
		return domain.ErrNotFound
	}
	if err := r.q.DeleteCommissionMaterials(ctx, c.ID); err != nil {
		return fmt.Errorf("replace commission materials (delete): %w", err)
	}
	for _, m := range c.RequiredMaterials {
		if err := r.q.InsertCommissionMaterial(ctx, sqlcgen.InsertCommissionMaterialParams{
			CommissionID: c.ID,
			MaterialID:   m.MaterialID,
			Quantity:     m.Quantity,
		}); err != nil {
			return fmt.Errorf("replace commission materials (insert): %w", err)
		}
	}
	return nil
}

func (r *commissionRepo) GetByID(ctx context.Context, id uuid.UUID) (domain.Commission, error) {
	row, err := r.q.GetCommissionByID(ctx, id)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return domain.Commission{}, domain.ErrNotFound
		}
		return domain.Commission{}, fmt.Errorf("get commission by id: %w", err)
	}
	return r.hydrateRow(ctx, row)
}

func (r *commissionRepo) GetByIDForUpdate(ctx context.Context, id uuid.UUID) (domain.Commission, error) {
	row, err := r.q.GetCommissionByIDForUpdate(ctx, id)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return domain.Commission{}, domain.ErrNotFound
		}
		return domain.Commission{}, fmt.Errorf("get commission by id for update: %w", err)
	}
	return r.hydrateRow(ctx, row)
}

func (r *commissionRepo) GetByReservationID(ctx context.Context, reservationID uuid.UUID) (domain.Commission, error) {
	row, err := r.q.GetCommissionByReservationID(ctx, &reservationID)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return domain.Commission{}, domain.ErrNotFound
		}
		return domain.Commission{}, fmt.Errorf("get commission by reservation id: %w", err)
	}
	return r.hydrateRow(ctx, row)
}

func (r *commissionRepo) GetByReservationIDForUpdate(ctx context.Context, reservationID uuid.UUID) (domain.Commission, error) {
	row, err := r.q.GetCommissionByReservationIDForUpdate(ctx, &reservationID)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return domain.Commission{}, domain.ErrNotFound
		}
		return domain.Commission{}, fmt.Errorf("get commission by reservation id for update: %w", err)
	}
	return r.hydrateRow(ctx, row)
}

func (r *commissionRepo) List(ctx context.Context, filter domain.CommissionFilter) ([]domain.Commission, int, error) {
	statusArg := toPGText(string(filter.Status))
	categoryArg := toPGText(string(filter.ItemCategory))
	priorityArg := toPGText(string(filter.Priority))

	total, err := r.q.CountCommissions(ctx, sqlcgen.CountCommissionsParams{
		Status:          statusArg,
		AssignedSmithID: filter.AssignedSmithID,
		PatronID:        filter.PatronID,
		ItemCategory:    categoryArg,
		Priority:        priorityArg,
	})
	if err != nil {
		return nil, 0, fmt.Errorf("count commissions: %w", err)
	}

	rows, err := r.q.ListCommissions(ctx, sqlcgen.ListCommissionsParams{
		Limit:           int32(filter.Limit),
		Offset:          int32(filter.Offset),
		Status:          statusArg,
		AssignedSmithID: filter.AssignedSmithID,
		PatronID:        filter.PatronID,
		ItemCategory:    categoryArg,
		Priority:        priorityArg,
	})
	if err != nil {
		return nil, 0, fmt.Errorf("list commissions: %w", err)
	}
	if len(rows) == 0 {
		return []domain.Commission{}, int(total), nil
	}

	ids := make([]uuid.UUID, len(rows))
	for i, row := range rows {
		ids[i] = row.ID
	}
	mats, err := r.q.ListCommissionMaterialsByCommissionIDs(ctx, ids)
	if err != nil {
		return nil, 0, fmt.Errorf("list commission materials batch: %w", err)
	}
	byCommission := make(map[uuid.UUID][]domain.MaterialRequirement, len(rows))
	for _, m := range mats {
		byCommission[m.CommissionID] = append(byCommission[m.CommissionID], domain.MaterialRequirement{
			MaterialID: m.MaterialID,
			Quantity:   m.Quantity,
		})
	}

	items := make([]domain.Commission, 0, len(rows))
	for _, row := range rows {
		reqs := byCommission[row.ID]
		if reqs == nil {
			reqs = []domain.MaterialRequirement{}
		}
		items = append(items, mapCommissionRow(row, reqs))
	}
	return items, int(total), nil
}

func (r *commissionRepo) hydrateRow(ctx context.Context, row sqlcgen.Commission) (domain.Commission, error) {
	mats, err := r.q.ListCommissionMaterials(ctx, row.ID)
	if err != nil {
		return domain.Commission{}, fmt.Errorf("list commission materials: %w", err)
	}
	reqs := make([]domain.MaterialRequirement, 0, len(mats))
	for _, m := range mats {
		reqs = append(reqs, domain.MaterialRequirement{
			MaterialID: m.MaterialID,
			Quantity:   m.Quantity,
		})
	}
	return mapCommissionRow(row, reqs), nil
}

func mapCommissionRow(row sqlcgen.Commission, reqs []domain.MaterialRequirement) domain.Commission {
	var quoted *int64
	if row.QuotedAmount.Valid {
		v := row.QuotedAmount.Int64
		quoted = &v
	}
	return domain.Commission{
		ID:                   row.ID,
		PatronID:             row.PatronID,
		Title:                row.Title,
		Description:          row.Description,
		ItemCategory:         domain.ItemCategory(row.ItemCategory),
		Priority:             domain.Priority(row.Priority),
		Status:               domain.Status(row.Status),
		RequiredMaterials:    reqs,
		AssignedSmithID:      row.AssignedSmithID,
		ReservationID:        row.ReservationID,
		ReservationKey:       row.ReservationKey,
		ReservationAttempt:   int(row.ReservationAttempt),
		ReservationStatus:    domain.ReservationStatus(row.ReservationStatus),
		ReservationExpiresAt: row.ReservationExpiresAt,
		QuotedAmount:         quoted,
		QuotedCurrency:       row.QuotedCurrency,
		QuotedAt:             row.QuotedAt,
		ApprovedBy:           row.ApprovedBy,
		ApprovedAt:           row.ApprovedAt,
		StartedAt:            row.StartedAt,
		CompletedAt:          row.CompletedAt,
		CancelledAt:          row.CancelledAt,
		CancellationReason:   row.CancellationReason,
		CompletionNotes:      row.CompletionNotes,
		CreatedBy:            row.CreatedBy,
		CreatedAt:            row.CreatedAt,
		UpdatedAt:            row.UpdatedAt,
	}
}

func toPGInt8(v *int64) pgtype.Int8 {
	if v == nil {
		return pgtype.Int8{}
	}
	return pgtype.Int8{Int64: *v, Valid: true}
}

func toPGText(v string) pgtype.Text {
	if v == "" {
		return pgtype.Text{}
	}
	return pgtype.Text{String: v, Valid: true}
}

func toPGBool(v *bool) pgtype.Bool {
	if v == nil {
		return pgtype.Bool{}
	}
	return pgtype.Bool{Bool: *v, Valid: true}
}
