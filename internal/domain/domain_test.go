package domain

import (
	"errors"
	"math"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
)

func TestNewCommissionValidationAndDefaults(t *testing.T) {
	now := time.Date(2026, 12, 24, 12, 0, 0, 0, time.UTC)
	matID := uuid.New()

	c, err := NewCommission(
		uuid.New(), uuid.New(), uuid.New(),
		"  Reforge Narsil  ", "  Royal blade  ",
		CategoryBlades, "",
		[]MaterialRequirement{
			{MaterialID: matID, Quantity: 2},
			{MaterialID: matID, Quantity: 3},
		},
		now,
	)
	if err != nil {
		t.Fatalf("NewCommission: %v", err)
	}
	if c.Title != "Reforge Narsil" || c.Priority != PriorityStandard || c.Status != StatusSubmitted {
		t.Fatalf("unexpected commission defaults: %+v", c)
	}
	if len(c.RequiredMaterials) != 1 || c.RequiredMaterials[0].Quantity != 5 {
		t.Fatalf("expected merged materials quantity 5, got %+v", c.RequiredMaterials)
	}
	if attempt, key := c.NextReservationAttempt(); attempt != 1 || !strings.HasSuffix(key, ":v1") {
		t.Fatalf("unexpected reservation key attempt=%d key=%q", attempt, key)
	}

	// Validation error branches
	if _, err := NewCommission(uuid.New(), uuid.New(), uuid.New(), "", "", CategoryBlades, PriorityStandard, nil, now); !errors.Is(err, ErrValidation) {
		t.Fatal("expected validation error for empty title")
	}
	if _, err := NewCommission(uuid.New(), uuid.New(), uuid.New(), "X", strings.Repeat("a", 2001), CategoryBlades, PriorityStandard, nil, now); !errors.Is(err, ErrValidation) {
		t.Fatal("expected validation error for long description")
	}
	if _, err := NewCommission(uuid.New(), uuid.Nil, uuid.New(), "X", "", CategoryBlades, PriorityStandard, nil, now); !errors.Is(err, ErrValidation) {
		t.Fatal("expected validation error for nil patron_id")
	}
	if _, err := NewCommission(uuid.New(), uuid.New(), uuid.New(), "X", "", "bogus", PriorityStandard, nil, now); !errors.Is(err, ErrValidation) {
		t.Fatal("expected validation error for invalid category")
	}
	if _, err := NewCommission(uuid.New(), uuid.New(), uuid.New(), "X", "", CategoryBlades, "bogus", nil, now); !errors.Is(err, ErrValidation) {
		t.Fatal("expected validation error for invalid priority")
	}
	if _, err := NormalizeMaterialRequirements([]MaterialRequirement{{MaterialID: uuid.Nil, Quantity: 1}}); !errors.Is(err, ErrValidation) {
		t.Fatal("expected validation error for nil material_id")
	}
	if _, err := NormalizeMaterialRequirements([]MaterialRequirement{{MaterialID: matID, Quantity: 0}}); !errors.Is(err, ErrValidation) {
		t.Fatal("expected validation error for non-positive quantity")
	}
	if _, err := NormalizeMaterialRequirements([]MaterialRequirement{
		{MaterialID: matID, Quantity: math.MaxInt64},
		{MaterialID: matID, Quantity: 1},
	}); !errors.Is(err, ErrValidation) {
		t.Fatal("expected validation error for int64 quantity overflow")
	}
	// Exact math.MaxInt64 sum succeeds (overflow boundary: > vs >=)
	maxMerged, err := NormalizeMaterialRequirements([]MaterialRequirement{
		{MaterialID: matID, Quantity: math.MaxInt64 - 1},
		{MaterialID: matID, Quantity: 1},
	})
	if err != nil || len(maxMerged) != 1 || maxMerged[0].Quantity != math.MaxInt64 {
		t.Fatalf("expected exact math.MaxInt64 sum to succeed, got %+v err=%v", maxMerged, err)
	}

	// UTF-8 rune count validation: 200 multi-byte runes allowed, 201 rejected; 2000 allowed, 2001 rejected.
	if _, err := NewCommission(uuid.New(), uuid.New(), uuid.New(), strings.Repeat("é", 200), strings.Repeat("剑", 2000), CategoryBlades, PriorityStandard, nil, now); err != nil {
		t.Fatalf("expected 200-rune title and 2000-rune description to succeed: %v", err)
	}
	if _, err := NewCommission(uuid.New(), uuid.New(), uuid.New(), strings.Repeat("é", 201), "", CategoryBlades, PriorityStandard, nil, now); !errors.Is(err, ErrValidation) {
		t.Fatal("expected validation error for 201-rune title")
	}
	if _, err := NewCommission(uuid.New(), uuid.New(), uuid.New(), "X", strings.Repeat("剑", 2001), CategoryBlades, PriorityStandard, nil, now); !errors.Is(err, ErrValidation) {
		t.Fatal("expected validation error for 2001-rune description")
	}

	// All 8 outbound commission events implement the sealed DomainEvent marker interface.
	events := []DomainEvent{
		CommissionSubmittedEvent{},
		CommissionQuotedEvent{},
		CommissionApprovedEvent{},
		CommissionAssignedEvent{},
		CommissionStartedEvent{},
		CommissionCompletedEvent{},
		CommissionCancelledEvent{},
		CommissionMaterialsExpiredEvent{},
	}
	for _, ev := range events {
		ev.isDomainEvent()
	}
}

func TestStatusGuardsAndRoles(t *testing.T) {
	if !StatusSubmitted.Valid() || Status("nope").Valid() {
		t.Fatal("unexpected status validation")
	}
	if !StatusCompleted.IsTerminal() || !StatusCancelled.IsTerminal() || StatusInProgress.IsTerminal() {
		t.Fatal("unexpected terminal status checks")
	}
	c := Commission{Status: StatusSubmitted}
	if !c.CanApprove() || !c.CanAssign() || c.CanStart() || c.CanComplete() || !c.CanCancel() {
		t.Fatal("unexpected submitted transition guards")
	}
	c.Status = StatusApproved
	if c.CanApprove() || !c.CanAssign() || !c.CanStart() || c.CanComplete() || !c.CanCancel() {
		t.Fatal("unexpected approved transition guards")
	}
	c.Status = StatusMaterialsExpired
	if !c.CanApprove() || !c.CanAssign() || c.CanStart() || c.CanComplete() || !c.CanCancel() {
		t.Fatal("unexpected materials_expired transition guards")
	}
	c.Status = StatusInProgress
	if c.CanApprove() || c.CanAssign() || c.CanStart() || !c.CanComplete() || !c.CanCancel() {
		t.Fatal("unexpected in_progress transition guards")
	}
	c.Status = StatusCompleted
	if c.CanCancel() {
		t.Fatal("completed commission must not be cancellable")
	}
	if !HasAnyRole([]Role{RoleSmith}, RoleSteward, RoleSmith) || HasAnyRole([]Role{RolePatron}, RoleSteward) {
		t.Fatal("unexpected HasAnyRole result")
	}
}
