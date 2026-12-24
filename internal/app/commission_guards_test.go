package app

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/rojoherrero/rivendell-forge-commissions/internal/domain"
)

func TestCancelCompensatingReleaseAndRBACGuards(t *testing.T) {
	repos := newFakeRepos()
	mats := &fakeMaterialsClient{}
	svc := NewCommissionService(repos, mats, fixedClock{t: time.Now().UTC()}, nil)

	patron := Actor{UserID: uuid.New(), Roles: []domain.Role{domain.RolePatron}}
	steward := Actor{UserID: uuid.New(), Roles: []domain.Role{domain.RoleSteward}}
	smith := Actor{UserID: uuid.New(), Roles: []domain.Role{domain.RoleSmith}}
	matID := uuid.New()
	ctx := context.Background()

	// Smith cannot submit
	if _, err := svc.SubmitCommission(ctx, smith, SubmitCommissionInput{Title: "Nope", ItemCategory: domain.CategoryBlades}); !errors.Is(err, domain.ErrForbidden) {
		t.Fatalf("expected ErrForbidden for smith submit, got %v", err)
	}

	// Patron can cancel own submitted commission
	c1, _ := svc.SubmitCommission(ctx, patron, SubmitCommissionInput{Title: "Dagger", ItemCategory: domain.CategoryBlades})
	c1, err := svc.CancelCommission(ctx, patron, c1.ID, "changed mind")
	if err != nil || c1.Status != domain.StatusCancelled {
		t.Fatalf("patron cancel submitted failed: %v", err)
	}

	// Steward approves c2 with material, patron cannot cancel approved, steward cancels -> releases reservation
	c2, _ := svc.SubmitCommission(ctx, steward, SubmitCommissionInput{
		PatronID:          &patron.UserID,
		Title:             "Helm",
		ItemCategory:      domain.CategoryArmor,
		RequiredMaterials: []domain.MaterialRequirement{{MaterialID: matID, Quantity: 1}},
	})
	c2, err = svc.ApproveCommission(ctx, steward, c2.ID, ApproveCommissionInput{})
	if err != nil {
		t.Fatalf("approve c2: %v", err)
	}
	if _, err := svc.CancelCommission(ctx, patron, c2.ID, "nope"); !errors.Is(err, domain.ErrForbidden) {
		t.Fatalf("expected ErrForbidden for patron cancelling approved, got %v", err)
	}
	c2, err = svc.CancelCommission(ctx, steward, c2.ID, "out of scope")
	if err != nil || c2.Status != domain.StatusCancelled || c2.ReservationStatus != domain.ReservationReleased || len(mats.releasedIDs) != 1 {
		t.Fatalf("steward cancel approved: %+v err=%v", c2, err)
	}

	// Compensating release when DB update fails during ApproveCommission
	c3, _ := svc.SubmitCommission(ctx, steward, SubmitCommissionInput{
		Title:             "Ring",
		ItemCategory:      domain.CategoryJewelry,
		RequiredMaterials: []domain.MaterialRequirement{{MaterialID: matID, Quantity: 1}},
	})
	repos.failUpdate = true
	if _, err := svc.ApproveCommission(ctx, steward, c3.ID, ApproveCommissionInput{}); err == nil {
		t.Fatal("expected DB error on approve")
	}
	if len(mats.releasedIDs) != 2 {
		t.Fatalf("expected compensating release call, got %d releases", len(mats.releasedIDs))
	}

	// Exercise remaining validation & transition guards
	repos.failUpdate = false
	if _, err := svc.ListProjectedSmiths(ctx, patron, domain.SmithProjectionFilter{}); !errors.Is(err, domain.ErrForbidden) {
		t.Fatal("expected ErrForbidden for patron listing smiths")
	}
	if _, err := svc.CheckCommissionMaterials(ctx, patron, c3.ID, nil); !errors.Is(err, domain.ErrForbidden) {
		t.Fatal("expected ErrForbidden for patron checking materials")
	}
	resEmpty, err := svc.CheckCommissionMaterials(ctx, steward, c3.ID, []domain.MaterialRequirement{})
	if err != nil || !resEmpty.AllSufficient {
		t.Fatalf("expected empty override materials to return AllSufficient=true, got %+v err=%v", resEmpty, err)
	}
	if _, err := svc.ApproveCommission(ctx, patron, c3.ID, ApproveCommissionInput{}); !errors.Is(err, domain.ErrForbidden) {
		t.Fatal("expected ErrForbidden for patron approve")
	}
	if _, err := svc.ApproveCommission(ctx, steward, c3.ID, ApproveCommissionInput{ReservationTTLSeconds: -1}); !errors.Is(err, domain.ErrValidation) {
		t.Fatal("expected ErrValidation for negative TTL")
	}
	negQuote := int64(-5)
	if _, err := svc.ApproveCommission(ctx, steward, c3.ID, ApproveCommissionInput{QuotedAmount: &negQuote}); !errors.Is(err, domain.ErrValidation) {
		t.Fatal("expected ErrValidation for negative quote")
	}
	// Approve zero-material commission skips gRPC reserve cleanly
	zeroMats := []domain.MaterialRequirement{}
	cZero, err := svc.ApproveCommission(ctx, steward, c3.ID, ApproveCommissionInput{RequiredMaterials: &zeroMats})
	if err != nil || cZero.ReservationStatus != domain.ReservationNone {
		t.Fatalf("expected zero-material approve with ReservationNone, got %+v err=%v", cZero, err)
	}
	// Start without assigned smith -> ErrConflict
	if _, err := svc.StartCommission(ctx, steward, cZero.ID); !errors.Is(err, domain.ErrConflict) {
		t.Fatalf("expected ErrConflict starting unassigned commission, got %v", err)
	}
	// Assign unknown smith -> ErrConflict; nil smith -> ErrValidation
	if _, err := svc.AssignSmith(ctx, steward, cZero.ID, uuid.Nil); !errors.Is(err, domain.ErrValidation) {
		t.Fatal("expected ErrValidation for nil smith id")
	}
	if _, err := svc.AssignSmith(ctx, steward, cZero.ID, uuid.New()); !errors.Is(err, domain.ErrConflict) {
		t.Fatal("expected ErrConflict for unknown smith")
	}
	// Complete while approved -> ErrInvalidTransition
	if _, err := svc.CompleteCommission(ctx, steward, cZero.ID, ""); !errors.Is(err, domain.ErrInvalidTransition) {
		t.Fatal("expected ErrInvalidTransition completing approved commission")
	}
	// Non-expired MaterialsReleased is ignored cleanly
	syncSvc := NewEventSyncService(repos, nil)
	if err := syncSvc.HandleMaterialsReleased(ctx, "forge.materials.v1.released", domain.MaterialsReleasedEvent{
		EventID: uuid.New(), ReservationID: uuid.New(), Expired: false,
	}); err != nil {
		t.Fatalf("non-expired release should be no-op: %v", err)
	}
}
