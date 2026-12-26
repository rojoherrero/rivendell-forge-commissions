package app

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/rojoherrero/rivendell-forge-commissions/internal/domain"
)

func TestCommissionFullLifecycleAndReReserveAfterExpiry(t *testing.T) {
	repos := newFakeRepos()
	mats := &fakeMaterialsClient{checkResp: MaterialsAvailabilityResult{AllSufficient: true}}
	clk := fixedClock{t: time.Date(2026, 12, 24, 14, 0, 0, 0, time.UTC)}
	svc := NewCommissionService(repos, repos, fakeSmithAdapter{r: repos}, mats, clk, nil)
	syncSvc := NewEventSyncService(repos, clk)

	patron := Actor{UserID: uuid.New(), Roles: []domain.Role{domain.RolePatron}}
	otherPatron := Actor{UserID: uuid.New(), Roles: []domain.Role{domain.RolePatron}}
	steward := Actor{UserID: uuid.New(), Roles: []domain.Role{domain.RoleSteward}}
	smithID := uuid.New()
	smith := Actor{UserID: smithID, Roles: []domain.Role{domain.RoleSmith}}
	matID := uuid.New()

	ctx := WithCorrelationID(context.Background(), "req-1")

	// Hydrate smith projection via FORGE_SMITHS events (with idempotency check)
	evID := uuid.New()
	if err := syncSvc.HandleSmithOnboarded(ctx, "forge.smiths.v1.onboarded", domain.SmithOnboardedEvent{
		EventID: evID, IdentityID: smithID, DisplayName: "Celebrimbor", Rank: "master", Availability: "available",
	}); err != nil {
		t.Fatalf("HandleSmithOnboarded: %v", err)
	}
	if err := syncSvc.HandleSmithOnboarded(ctx, "forge.smiths.v1.onboarded", domain.SmithOnboardedEvent{
		EventID: evID, IdentityID: smithID, DisplayName: "Changed", Rank: "apprentice", Availability: "resting",
	}); err != nil {
		t.Fatalf("duplicate onboarded: %v", err)
	}
	if repos.smiths[smithID].DisplayName != "Celebrimbor" {
		t.Fatalf("expected idempotent ignore on duplicate event")
	}

	if err := syncSvc.HandleSmithProfileUpdated(ctx, "forge.smiths.v1.profile_updated", domain.SmithProfileUpdatedEvent{
		EventID: uuid.New(), IdentityID: smithID, DisplayName: "Celebrimbor", Rank: "master", Specialties: []domain.ItemCategory{domain.CategoryBlades}, Bio: "Ringmaker",
	}); err != nil {
		t.Fatalf("HandleSmithProfileUpdated: %v", err)
	}
	if err := syncSvc.HandleSmithAvailabilityChanged(ctx, "forge.smiths.v1.availability_changed", domain.SmithAvailabilityChangedEvent{
		EventID: uuid.New(), IdentityID: smithID, CurrentAvailability: "forging",
	}); err != nil {
		t.Fatalf("HandleSmithAvailabilityChanged: %v", err)
	}

	// Patron submits commission
	c, err := svc.SubmitCommission(ctx, patron, SubmitCommissionInput{
		PatronID:          &otherPatron.UserID,
		Title:             "Anduril",
		ItemCategory:      domain.CategoryBlades,
		Priority:          domain.PriorityRoyal,
		RequiredMaterials: []domain.MaterialRequirement{{MaterialID: matID, Quantity: 2}},
	})
	if err != nil {
		t.Fatalf("SubmitCommission: %v", err)
	}
	if c.PatronID != patron.UserID {
		t.Fatalf("expected patron_id forced to caller")
	}

	if _, err := svc.GetCommission(ctx, otherPatron, c.ID); !errors.Is(err, domain.ErrForbidden) {
		t.Fatalf("expected ErrForbidden for other patron, got %v", err)
	}
	list, total, err := svc.ListCommissions(ctx, patron, domain.CommissionFilter{})
	if err != nil || total != 1 || len(list) != 1 {
		t.Fatalf("ListCommissions: total=%d err=%v", total, err)
	}

	projected, err := svc.ListProjectedSmiths(ctx, steward, domain.SmithProjectionFilter{})
	if err != nil || len(projected) != 1 {
		t.Fatalf("ListProjectedSmiths: len=%d err=%v", len(projected), err)
	}
	avail, err := svc.CheckCommissionMaterials(ctx, steward, c.ID, nil)
	if err != nil || !avail.AllSufficient || mats.checkCalled != 1 {
		t.Fatalf("CheckCommissionMaterials: %+v err=%v", avail, err)
	}

	// Approve with quote -> reserves v1 & emits Approved + Quoted
	quote := int64(1500)
	c, err = svc.ApproveCommission(ctx, steward, c.ID, ApproveCommissionInput{
		QuotedAmount:    &quote,
		AssignedSmithID: &smithID,
	})
	if err != nil {
		t.Fatalf("ApproveCommission v1: %v", err)
	}
	if c.Status != domain.StatusApproved || c.ReservationAttempt != 1 || c.ReservationStatus != domain.ReservationReserved {
		t.Fatalf("unexpected approved state: %+v", c)
	}

	// Simulate reservation expiry event -> materials_expired
	if err := syncSvc.HandleMaterialsReleased(ctx, "forge.materials.v1.released", domain.MaterialsReleasedEvent{
		EventID: uuid.New(), ReservationID: *c.ReservationID, CommissionID: c.ID, Reason: "ttl expired", Expired: true,
	}); err != nil {
		t.Fatalf("HandleMaterialsReleased: %v", err)
	}
	expiredC, _ := svc.GetCommission(ctx, steward, c.ID)
	if expiredC.Status != domain.StatusMaterialsExpired || expiredC.ReservationStatus != domain.ReservationExpired {
		t.Fatalf("expected materials_expired, got %+v", expiredC)
	}

	// Re-approve -> reserves v2 cleanly
	c, err = svc.ApproveCommission(ctx, steward, c.ID, ApproveCommissionInput{})
	if err != nil {
		t.Fatalf("ApproveCommission v2: %v", err)
	}
	if c.ReservationAttempt != 2 || c.ReservationKey != "commission:"+c.ID.String()+":v2" {
		t.Fatalf("expected v2 reservation key, got attempt=%d key=%q", c.ReservationAttempt, c.ReservationKey)
	}

	// Deactivate assigned smith -> assigned_smith_id stays, active=false, /start blocked
	if err := syncSvc.HandleSmithDeactivated(ctx, "forge.smiths.v1.deactivated", domain.SmithDeactivatedEvent{
		EventID: uuid.New(), IdentityID: smithID, Reason: "sailed west",
	}); err != nil {
		t.Fatalf("HandleSmithDeactivated: %v", err)
	}
	gotAfterDeact, _ := svc.GetCommission(ctx, steward, c.ID)
	if gotAfterDeact.AssignedSmithID == nil || gotAfterDeact.AssignedSmith == nil || gotAfterDeact.AssignedSmith.Active {
		t.Fatalf("expected assigned smith retained with active=false, got %+v", gotAfterDeact.AssignedSmith)
	}
	if _, err := svc.StartCommission(ctx, smith, c.ID); !errors.Is(err, domain.ErrConflict) {
		t.Fatalf("expected ErrConflict starting with deactivated smith, got %v", err)
	}

	// Reassign to active smith, then Start -> Complete
	smith2ID := uuid.New()
	smith2 := Actor{UserID: smith2ID, Roles: []domain.Role{domain.RoleSmith}}
	_ = syncSvc.HandleSmithOnboarded(ctx, "forge.smiths.v1.onboarded", domain.SmithOnboardedEvent{
		EventID: uuid.New(), IdentityID: smith2ID, DisplayName: "Telchar", Rank: "master", Availability: "available",
	})
	c, err = svc.AssignSmith(ctx, steward, c.ID, smith2ID)
	if err != nil || *c.AssignedSmithID != smith2ID {
		t.Fatalf("AssignSmith: %v", err)
	}

	c, err = svc.StartCommission(ctx, smith2, c.ID)
	if err != nil || c.Status != domain.StatusInProgress || c.ReservationStatus != domain.ReservationConsumed || len(mats.consumedIDs) != 1 {
		t.Fatalf("StartCommission: %+v err=%v", c, err)
	}

	c, err = svc.CompleteCommission(ctx, smith2, c.ID, "Quenched in starlight")
	if err != nil || c.Status != domain.StatusCompleted || c.CompletionNotes != "Quenched in starlight" {
		t.Fatalf("CompleteCommission: %+v err=%v", c, err)
	}
}
