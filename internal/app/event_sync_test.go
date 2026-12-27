package app

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/rojoherrero/rivendell-forge-commissions/internal/domain"
)

func TestEventSyncIdempotencyErrorsAndGuards(t *testing.T) {
	repos := newFakeRepos()
	mats := &fakeMaterialsClient{}
	svc := NewCommissionService(repos, repos, fakeSmithAdapter{r: repos}, mats, fixedClock{t: time.Now().UTC()}, nil)
	// Nil clock defaults to SystemClock
	syncSvc := NewEventSyncService(repos, nil)
	ctx := context.Background()

	smithID := uuid.New()
	if err := syncSvc.HandleSmithOnboarded(ctx, "forge.smiths.v1.onboarded", domain.SmithOnboardedEvent{
		EventID: uuid.New(), IdentityID: smithID, DisplayName: "Aule", Rank: "master", Availability: "available",
	}); err != nil {
		t.Fatalf("onboard with nil clock: %v", err)
	}
	if repos.smiths[smithID].UpdatedAt.IsZero() {
		t.Fatal("expected non-zero UpdatedAt from default SystemClock")
	}

	// Duplicate event IDs on ProfileUpdated, AvailabilityChanged, and Deactivated are idempotently ignored
	profEvID := uuid.New()
	_ = syncSvc.HandleSmithProfileUpdated(ctx, "s", domain.SmithProfileUpdatedEvent{EventID: profEvID, IdentityID: smithID, DisplayName: "First"})
	_ = syncSvc.HandleSmithProfileUpdated(ctx, "s", domain.SmithProfileUpdatedEvent{EventID: profEvID, IdentityID: smithID, DisplayName: "Duplicate"})
	if repos.smiths[smithID].DisplayName != "First" {
		t.Fatalf("expected duplicate ProfileUpdated ignored, got %q", repos.smiths[smithID].DisplayName)
	}

	availEvID := uuid.New()
	_ = syncSvc.HandleSmithAvailabilityChanged(ctx, "s", domain.SmithAvailabilityChangedEvent{EventID: availEvID, IdentityID: smithID, CurrentAvailability: "forging"})
	_ = syncSvc.HandleSmithAvailabilityChanged(ctx, "s", domain.SmithAvailabilityChangedEvent{EventID: availEvID, IdentityID: smithID, CurrentAvailability: "resting"})
	if repos.smiths[smithID].Availability != "forging" {
		t.Fatalf("expected duplicate AvailabilityChanged ignored, got %q", repos.smiths[smithID].Availability)
	}

	deactEvID := uuid.New()
	_ = syncSvc.HandleSmithDeactivated(ctx, "s", domain.SmithDeactivatedEvent{EventID: deactEvID, IdentityID: smithID})
	repos.smiths[smithID] = domain.SmithProjection{IdentityID: smithID, Active: true}
	_ = syncSvc.HandleSmithDeactivated(ctx, "s", domain.SmithDeactivatedEvent{EventID: deactEvID, IdentityID: smithID})
	if !repos.smiths[smithID].Active {
		t.Fatal("expected duplicate Deactivated ignored")
	}

	// MarkProcessed errors propagate across all handlers
	repos.failMarkProcessed = true
	if err := syncSvc.HandleSmithProfileUpdated(ctx, "s", domain.SmithProfileUpdatedEvent{EventID: uuid.New()}); err == nil {
		t.Fatal("expected error from MarkProcessed on ProfileUpdated")
	}
	if err := syncSvc.HandleSmithAvailabilityChanged(ctx, "s", domain.SmithAvailabilityChangedEvent{EventID: uuid.New()}); err == nil {
		t.Fatal("expected error from MarkProcessed on AvailabilityChanged")
	}
	if err := syncSvc.HandleSmithDeactivated(ctx, "s", domain.SmithDeactivatedEvent{EventID: uuid.New()}); err == nil {
		t.Fatal("expected error from MarkProcessed on Deactivated")
	}
	if err := syncSvc.HandleMaterialsReleased(ctx, "s", domain.MaterialsReleasedEvent{EventID: uuid.New(), Expired: true}); err == nil {
		t.Fatal("expected error from MarkProcessed on MaterialsReleased")
	}
	repos.failMarkProcessed = false

	// HandleMaterialsReleased: ignores duplicate EventID, ignores already in_progress / consumed commissions, propagates Update error
	steward := Actor{UserID: uuid.New(), Roles: []domain.Role{domain.RoleSteward}}
	matID := uuid.New()
	c, _ := svc.SubmitCommission(ctx, steward, SubmitCommissionInput{
		Title: "Expiry Guards", ItemCategory: domain.CategoryBlades,
		RequiredMaterials: []domain.MaterialRequirement{{MaterialID: matID, Quantity: 1}},
	})
	c, _ = svc.ApproveCommission(ctx, steward, c.ID, ApproveCommissionInput{AssignedSmithID: &smithID})

	// Non-reserved status (in_progress + consumed) -> no-op
	cStarted, _ := svc.StartCommission(ctx, steward, c.ID)
	if err := syncSvc.HandleMaterialsReleased(ctx, "m", domain.MaterialsReleasedEvent{
		EventID: uuid.New(), ReservationID: *cStarted.ReservationID, Expired: true,
	}); err != nil {
		t.Fatalf("expired release for in_progress commission should be no-op: %v", err)
	}
	if got, _ := repos.GetByID(ctx, cStarted.ID); got.Status != domain.StatusInProgress {
		t.Fatalf("expected commission to stay in_progress, got %s", got.Status)
	}

	// Approved but ReservationStatus != Reserved -> no-op
	c2, _ := svc.SubmitCommission(ctx, steward, SubmitCommissionInput{
		Title: "Expiry Guard 2", ItemCategory: domain.CategoryBlades,
		RequiredMaterials: []domain.MaterialRequirement{{MaterialID: matID, Quantity: 1}},
	})
	c2, _ = svc.ApproveCommission(ctx, steward, c2.ID, ApproveCommissionInput{})
	c2Mut := repos.commissions[c2.ID]
	c2Mut.ReservationStatus = domain.ReservationReleased
	repos.commissions[c2.ID] = c2Mut
	if err := syncSvc.HandleMaterialsReleased(ctx, "m", domain.MaterialsReleasedEvent{
		EventID: uuid.New(), ReservationID: *c2.ReservationID, Expired: true,
	}); err != nil {
		t.Fatalf("expired release when ReservationStatus!=Reserved should be no-op: %v", err)
	}
	if got, _ := repos.GetByID(ctx, c2.ID); got.Status != domain.StatusApproved {
		t.Fatalf("expected commission to stay approved, got %s", got.Status)
	}

	// Duplicate EventID on MaterialsReleased ignored; Update failure propagates
	c2Mut.ReservationStatus = domain.ReservationReserved
	repos.commissions[c2.ID] = c2Mut
	relEvID := uuid.New()
	repos.processed[relEvID] = true
	if err := syncSvc.HandleMaterialsReleased(ctx, "m", domain.MaterialsReleasedEvent{
		EventID: relEvID, ReservationID: *c2.ReservationID, Expired: true,
	}); err != nil {
		t.Fatalf("duplicate MaterialsReleased should be no-op: %v", err)
	}
	if got, _ := repos.GetByID(ctx, c2.ID); got.Status != domain.StatusApproved {
		t.Fatal("duplicate MaterialsReleased must not mutate commission")
	}

	repos.failUpdate = true
	if err := syncSvc.HandleMaterialsReleased(ctx, "m", domain.MaterialsReleasedEvent{
		EventID: uuid.New(), ReservationID: *c2.ReservationID, Expired: true,
	}); err == nil {
		t.Fatal("expected error when Update fails during HandleMaterialsReleased")
	}
	repos.failUpdate = false
}
