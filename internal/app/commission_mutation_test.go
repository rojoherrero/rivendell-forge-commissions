package app

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/rojoherrero/rivendell-forge-commissions/internal/domain"
)

func TestCommissionServiceBoundsPaginationAndOverrides(t *testing.T) {
	repos := newFakeRepos()
	mats := &fakeMaterialsClient{checkResp: MaterialsAvailabilityResult{AllSufficient: true}}
	// Nil clock & nil logger default cleanly without panicking
	svc := NewCommissionService(repos, repos, fakeSmithAdapter{r: repos}, mats, nil, nil)

	steward := Actor{UserID: uuid.New(), Roles: []domain.Role{domain.RoleSteward}}
	ctx := context.Background()

	// Manager passing &uuid.Nil keeps manager's own UserID as PatronID
	nilID := uuid.Nil
	c1, err := svc.SubmitCommission(ctx, steward, SubmitCommissionInput{
		PatronID:     &nilID,
		Title:        "Nil Patron Check",
		ItemCategory: domain.CategoryBlades,
	})
	if err != nil || c1.PatronID != steward.UserID || c1.CreatedAt.IsZero() {
		t.Fatalf("submit with nil patronID: c=%+v err=%v", c1, err)
	}

	// Submit propagates DB Create error
	repos.failCreate = true
	if _, err := svc.SubmitCommission(ctx, steward, SubmitCommissionInput{Title: "Fail", ItemCategory: domain.CategoryBlades}); err == nil {
		t.Fatal("expected error when Create fails")
	}
	repos.failCreate = false

	// Pagination limit & offset boundary clamping
	for _, tc := range []struct {
		inLimit, wantLimit   int
		inOffset, wantOffset int
	}{
		{0, 50, -5, 0},
		{-1, 50, -1, 0},
		{1, 1, 0, 0},
		{100, 100, 10, 10},
		{101, 50, 0, 0},
	} {
		if _, _, err := svc.ListCommissions(ctx, steward, domain.CommissionFilter{Limit: tc.inLimit, Offset: tc.inOffset}); err != nil {
			t.Fatalf("ListCommissions(%+v): %v", tc, err)
		}
		if repos.lastListFilter.Limit != tc.wantLimit || repos.lastListFilter.Offset != tc.wantOffset {
			t.Fatalf("filter clamp mismatch for (%d,%d): got (%d,%d), want (%d,%d)",
				tc.inLimit, tc.inOffset, repos.lastListFilter.Limit, repos.lastListFilter.Offset, tc.wantLimit, tc.wantOffset)
		}
	}

	// ListCommissions with zero assigned smiths skips GetByIDs
	beforeBatch := repos.smithGetByIDsCalls
	list, _, err := svc.ListCommissions(ctx, steward, domain.CommissionFilter{})
	if err != nil || len(list) != 1 || repos.smithGetByIDsCalls != beforeBatch {
		t.Fatalf("expected 0 GetByIDs calls when no assigned smiths, calls=%d err=%v", repos.smithGetByIDsCalls-beforeBatch, err)
	}

	// Mixed list (one assigned smith + one unassigned) attaches smith only to assigned one
	smithID := uuid.New()
	repos.smiths[smithID] = domain.SmithProjection{IdentityID: smithID, DisplayName: "Eol", Active: true}
	c2, _ := svc.SubmitCommission(ctx, steward, SubmitCommissionInput{Title: "Assigned", ItemCategory: domain.CategoryArmor})
	_, _ = svc.AssignSmith(ctx, steward, c2.ID, smithID)
	list, _, err = svc.ListCommissions(ctx, steward, domain.CommissionFilter{})
	if err != nil || len(list) != 2 {
		t.Fatalf("mixed ListCommissions: len=%d err=%v", len(list), err)
	}
	for _, item := range list {
		if item.ID == c1.ID && item.AssignedSmith != nil {
			t.Fatal("unassigned commission must not have AssignedSmith")
		}
		if item.ID == c2.ID && (item.AssignedSmith == nil || item.AssignedSmith.IdentityID != smithID) {
			t.Fatal("assigned commission must have hydrated AssignedSmith")
		}
	}

	// CheckCommissionMaterials with explicit override materials passes overrides (and rejects invalid override)
	matID := uuid.New()
	override := []domain.MaterialRequirement{{MaterialID: matID, Quantity: 4}}
	if _, err := svc.CheckCommissionMaterials(ctx, steward, c1.ID, override); err != nil {
		t.Fatalf("CheckCommissionMaterials override: %v", err)
	}
	if len(mats.lastCheckMaterials) != 1 || mats.lastCheckMaterials[0].MaterialID != matID || mats.lastCheckMaterials[0].Quantity != 4 {
		t.Fatalf("expected override materials sent to CheckAvailability, got %+v", mats.lastCheckMaterials)
	}
	if _, err := svc.CheckCommissionMaterials(ctx, steward, c1.ID, []domain.MaterialRequirement{{MaterialID: uuid.Nil, Quantity: 1}}); !errors.Is(err, domain.ErrValidation) {
		t.Fatalf("expected ErrValidation on invalid override materials, got %v", err)
	}
}

func TestApproveAndLifecycleBoundariesAndRBAC(t *testing.T) {
	repos := newFakeRepos()
	var logBuf bytes.Buffer
	logger := slog.New(slog.NewJSONHandler(&logBuf, &slog.HandlerOptions{Level: slog.LevelDebug}))
	mats := &fakeMaterialsClient{}
	svc := NewCommissionService(repos, repos, fakeSmithAdapter{r: repos}, mats, fixedClock{t: time.Now().UTC()}, logger)

	steward := Actor{UserID: uuid.New(), Roles: []domain.Role{domain.RoleSteward}}
	patron := Actor{UserID: uuid.New(), Roles: []domain.Role{domain.RolePatron}}
	assignedSmithID := uuid.New()
	assignedSmith := Actor{UserID: assignedSmithID, Roles: []domain.Role{domain.RoleSmith}}
	otherSmith := Actor{UserID: uuid.New(), Roles: []domain.Role{domain.RoleSmith}}
	repos.smiths[assignedSmithID] = domain.SmithProjection{IdentityID: assignedSmithID, DisplayName: "Celebrimbor", Active: true}
	matID := uuid.New()
	ctx := context.Background()

	// Exact QuotedAmount=0 and custom QuotedCurrency preserved
	cZeroQuote, _ := svc.SubmitCommission(ctx, steward, SubmitCommissionInput{Title: "Gift", ItemCategory: domain.CategoryJewelry})
	zeroAmt := int64(0)
	cZeroQuote, err := svc.ApproveCommission(ctx, steward, cZeroQuote.ID, ApproveCommissionInput{
		QuotedAmount:    &zeroAmt,
		QuotedCurrency:  "gold_coins",
		AssignedSmithID: &assignedSmithID,
	})
	if err != nil || cZeroQuote.QuotedAmount == nil || *cZeroQuote.QuotedAmount != 0 || cZeroQuote.QuotedCurrency != "gold_coins" {
		t.Fatalf("approve zero quote/custom currency: %+v err=%v", cZeroQuote, err)
	}

	// Zero-material StartCommission: RBAC checks (patron & other smith forbidden; unassigned smith forbidden)
	if _, err := svc.StartCommission(ctx, patron, cZeroQuote.ID); !errors.Is(err, domain.ErrForbidden) {
		t.Fatalf("expected ErrForbidden for patron start, got %v", err)
	}
	if _, err := svc.StartCommission(ctx, otherSmith, cZeroQuote.ID); !errors.Is(err, domain.ErrForbidden) {
		t.Fatalf("expected ErrForbidden for unassigned smith start, got %v", err)
	}
	cUnassigned, _ := svc.SubmitCommission(ctx, steward, SubmitCommissionInput{Title: "Unassigned", ItemCategory: domain.CategoryBlades})
	cUnassigned, _ = svc.ApproveCommission(ctx, steward, cUnassigned.ID, ApproveCommissionInput{})
	if _, err := svc.StartCommission(ctx, assignedSmith, cUnassigned.ID); !errors.Is(err, domain.ErrForbidden) {
		t.Fatalf("expected ErrForbidden for smith starting unassigned commission, got %v", err)
	}

	// Zero-material StartCommission DB failure skips ConsumeReservation and does NOT log reconciliation error
	logBuf.Reset()
	repos.failUpdate = true
	if _, err := svc.StartCommission(ctx, assignedSmith, cZeroQuote.ID); err == nil {
		t.Fatal("expected DB error on zero-material StartCommission")
	}
	if len(mats.consumedIDs) != 0 || strings.Contains(logBuf.String(), "manual reconciliation required") {
		t.Fatalf("zero-material start must not consume or log reconciliation, consumed=%d log=%s", len(mats.consumedIDs), logBuf.String())
	}
	repos.failUpdate = false

	// Start and Complete with exact 2000-rune notes; outbox event captures AssignedSmithID
	cZeroQuote, err = svc.StartCommission(ctx, assignedSmith, cZeroQuote.ID)
	if err != nil || len(mats.consumedIDs) != 0 {
		t.Fatalf("zero-material start: err=%v consumed=%d", err, len(mats.consumedIDs))
	}
	if _, err := svc.CompleteCommission(ctx, otherSmith, cZeroQuote.ID, "nope"); !errors.Is(err, domain.ErrForbidden) {
		t.Fatalf("expected ErrForbidden for other smith completing, got %v", err)
	}
	notes2000 := strings.Repeat("剑", 2000)
	repos.outbox = nil
	if _, err := svc.CompleteCommission(ctx, assignedSmith, cZeroQuote.ID, notes2000); err != nil {
		t.Fatalf("expected exact 2000-rune notes to succeed: %v", err)
	}
	if len(repos.outbox) != 1 {
		t.Fatalf("expected 1 completed outbox event, got %d", len(repos.outbox))
	}
	if ev, ok := repos.outbox[0].(domain.CommissionCompletedEvent); !ok || ev.AssignedSmithID != assignedSmithID {
		t.Fatalf("expected CommissionCompletedEvent with AssignedSmithID=%s, got %#v", assignedSmithID, repos.outbox[0])
	}

	// ApproveCommission: AlreadyExisted=true skips compensating ReleaseReservation; success release does NOT log warn
	cExisted, _ := svc.SubmitCommission(ctx, steward, SubmitCommissionInput{
		Title: "Idempotent", ItemCategory: domain.CategoryBlades,
		RequiredMaterials: []domain.MaterialRequirement{{MaterialID: matID, Quantity: 1}},
	})
	mats.reserveAlreadyExisted = true
	repos.failUpdate = true
	releasesBefore := len(mats.releasedIDs)
	if _, err := svc.ApproveCommission(ctx, steward, cExisted.ID, ApproveCommissionInput{}); err == nil {
		t.Fatal("expected DB error on approve")
	}
	if len(mats.releasedIDs) != releasesBefore {
		t.Fatal("must not compensating-release an AlreadyExisted reservation")
	}
	mats.reserveAlreadyExisted = false

	// Compensating release succeeds -> no warn log; fails -> warn log
	logBuf.Reset()
	mats.releaseErr = nil
	_, _ = svc.ApproveCommission(ctx, steward, cExisted.ID, ApproveCommissionInput{})
	if strings.Contains(logBuf.String(), "compensating material reservation release failed") {
		t.Fatalf("unexpected warn log when compensating release succeeded: %s", logBuf.String())
	}
	logBuf.Reset()
	mats.releaseErr = errors.New("boom")
	_, _ = svc.ApproveCommission(ctx, steward, cExisted.ID, ApproveCommissionInput{})
	if !strings.Contains(logBuf.String(), "compensating material reservation release failed") {
		t.Fatalf("expected warn log when compensating release failed, got %s", logBuf.String())
	}
	mats.releaseErr = nil
	repos.failUpdate = false

	// CancelCommission: exact 500-rune reason succeeds; default vs custom release reason; zero-material skips release
	cZeroCancel, _ := svc.SubmitCommission(ctx, steward, SubmitCommissionInput{Title: "ZeroCancel", ItemCategory: domain.CategoryBlades})
	cZeroCancel, _ = svc.ApproveCommission(ctx, steward, cZeroCancel.ID, ApproveCommissionInput{})
	releasesBefore = len(mats.releasedIDs)
	if _, err := svc.CancelCommission(ctx, steward, cZeroCancel.ID, strings.Repeat("é", 500)); err != nil {
		t.Fatalf("expected exact 500-rune cancel reason to succeed: %v", err)
	}
	if len(mats.releasedIDs) != releasesBefore {
		t.Fatal("zero-material cancel must not call ReleaseReservation")
	}

	cMatCancel1, _ := svc.SubmitCommission(ctx, steward, SubmitCommissionInput{
		Title: "CancelDefaultReason", ItemCategory: domain.CategoryBlades,
		RequiredMaterials: []domain.MaterialRequirement{{MaterialID: matID, Quantity: 1}},
	})
	cMatCancel1, _ = svc.ApproveCommission(ctx, steward, cMatCancel1.ID, ApproveCommissionInput{})
	if _, err := svc.CancelCommission(ctx, steward, cMatCancel1.ID, ""); err != nil || mats.lastReleaseReason != "Commission cancelled" {
		t.Fatalf("expected default release reason, got %q err=%v", mats.lastReleaseReason, err)
	}

	cMatCancel2, _ := svc.SubmitCommission(ctx, steward, SubmitCommissionInput{
		Title: "CancelCustomReason", ItemCategory: domain.CategoryBlades,
		RequiredMaterials: []domain.MaterialRequirement{{MaterialID: matID, Quantity: 1}},
	})
	cMatCancel2, _ = svc.ApproveCommission(ctx, steward, cMatCancel2.ID, ApproveCommissionInput{})
	if _, err := svc.CancelCommission(ctx, steward, cMatCancel2.ID, "Patron withdrew"); err != nil || mats.lastReleaseReason != "Patron withdrew" {
		t.Fatalf("expected custom release reason, got %q err=%v", mats.lastReleaseReason, err)
	}
}
