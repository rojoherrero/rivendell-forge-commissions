package domain

import (
	"fmt"
	"math"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
)

const DefaultQuotedCurrency = "silver_pieces"

// MaterialRequirement is a positive quantity of a specific material required for a commission.
type MaterialRequirement struct {
	MaterialID uuid.UUID
	Quantity   int64
}

// Commission is the core aggregate root for the Commissions bounded context.
type Commission struct {
	ID                   uuid.UUID
	PatronID             uuid.UUID
	Title                string
	Description          string
	ItemCategory         ItemCategory
	Priority             Priority
	Status               Status
	RequiredMaterials    []MaterialRequirement
	AssignedSmithID      *uuid.UUID
	AssignedSmith        *SmithProjection
	ReservationID        *uuid.UUID
	ReservationKey       string
	ReservationAttempt   int
	ReservationStatus    ReservationStatus
	ReservationExpiresAt *time.Time
	QuotedAmount         *int64
	QuotedCurrency       string
	QuotedAt             *time.Time
	ApprovedBy           *uuid.UUID
	ApprovedAt           *time.Time
	StartedAt            *time.Time
	CompletedAt          *time.Time
	CancelledAt          *time.Time
	CancellationReason   string
	CompletionNotes      string
	CreatedBy            uuid.UUID
	CreatedAt            time.Time
	UpdatedAt            time.Time
}

// NormalizeMaterialRequirements merges duplicate material IDs and validates positive quantities.
func NormalizeMaterialRequirements(items []MaterialRequirement) ([]MaterialRequirement, error) {
	if len(items) == 0 {
		return []MaterialRequirement{}, nil
	}
	order := make([]uuid.UUID, 0, len(items))
	totals := make(map[uuid.UUID]int64, len(items))
	for _, item := range items {
		if item.MaterialID == uuid.Nil {
			return nil, fmt.Errorf("%w: material_id is required", ErrValidation)
		}
		if item.Quantity <= 0 {
			return nil, fmt.Errorf("%w: material quantity must be > 0", ErrValidation)
		}
		if _, exists := totals[item.MaterialID]; !exists {
			order = append(order, item.MaterialID)
		}
		if totals[item.MaterialID] > math.MaxInt64-item.Quantity {
			return nil, fmt.Errorf("%w: material quantity overflow", ErrValidation)
		}
		totals[item.MaterialID] += item.Quantity
	}
	out := make([]MaterialRequirement, 0, len(order))
	for _, id := range order {
		out = append(out, MaterialRequirement{MaterialID: id, Quantity: totals[id]})
	}
	return out, nil
}

// NewCommission validates inputs and constructs a freshly submitted Commission.
func NewCommission(
	id, patronID, createdBy uuid.UUID,
	title, description string,
	category ItemCategory,
	priority Priority,
	materials []MaterialRequirement,
	now time.Time,
) (Commission, error) {
	title = strings.TrimSpace(title)
	if title == "" || utf8.RuneCountInString(title) > 200 {
		return Commission{}, fmt.Errorf("%w: title must be between 1 and 200 characters", ErrValidation)
	}
	description = strings.TrimSpace(description)
	if utf8.RuneCountInString(description) > 2000 {
		return Commission{}, fmt.Errorf("%w: description exceeds 2000 characters", ErrValidation)
	}
	if patronID == uuid.Nil {
		return Commission{}, fmt.Errorf("%w: patron_id is required", ErrValidation)
	}
	if !category.Valid() {
		return Commission{}, fmt.Errorf("%w: invalid item_category %q", ErrValidation, category)
	}
	if priority == "" {
		priority = PriorityStandard
	}
	if !priority.Valid() {
		return Commission{}, fmt.Errorf("%w: invalid priority %q", ErrValidation, priority)
	}
	norm, err := NormalizeMaterialRequirements(materials)
	if err != nil {
		return Commission{}, err
	}
	return Commission{
		ID:                 id,
		PatronID:           patronID,
		Title:              title,
		Description:        description,
		ItemCategory:       category,
		Priority:           priority,
		Status:             StatusSubmitted,
		RequiredMaterials:  norm,
		ReservationAttempt: 0,
		ReservationStatus:  ReservationNone,
		QuotedCurrency:     DefaultQuotedCurrency,
		CreatedBy:          createdBy,
		CreatedAt:          now.UTC(),
		UpdatedAt:          now.UTC(),
	}, nil
}

// CanApprove reports whether the commission can enter approved status.
func (c Commission) CanApprove() bool {
	return c.Status == StatusSubmitted || c.Status == StatusMaterialsExpired
}

// NextReservationAttempt computes the next reservation attempt and deterministic idempotency key.
func (c Commission) NextReservationAttempt() (int, string) {
	next := c.ReservationAttempt + 1
	return next, fmt.Sprintf("commission:%s:v%d", c.ID.String(), next)
}

// CanAssign reports whether a smith can be assigned or reassigned.
func (c Commission) CanAssign() bool {
	return c.Status == StatusSubmitted || c.Status == StatusApproved || c.Status == StatusMaterialsExpired
}

// CanStart reports whether forging can begin.
func (c Commission) CanStart() bool {
	return c.Status == StatusApproved
}

// CanComplete reports whether the commission can transition to completed.
func (c Commission) CanComplete() bool {
	return c.Status == StatusInProgress
}

// CanCancel reports whether the commission can transition to cancelled.
func (c Commission) CanCancel() bool {
	return !c.Status.IsTerminal()
}
