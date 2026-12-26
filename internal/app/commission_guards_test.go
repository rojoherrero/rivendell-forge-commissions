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

func TestCancelCompensatingReleaseAndRBACGuards(t *testing.T) {
	repos := newFakeRepos()
	mats := &fakeMaterialsClient{}
	svc := NewCommissionService(repos, repos, fakeSmithAdapter{r: repos}, mats, fixedClock{t: time.Now().UTC()}, nil)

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
	// UTF-8 rune count guards on notes and cancellation reason
	if _, err := svc.CompleteCommission(ctx, steward, cZero.ID, strings.Repeat("剑", 2001)); !errors.Is(err, domain.ErrValidation) {
		t.Fatal("expected ErrValidation for >2000 rune completion_notes")
	}
	if _, err := svc.CancelCommission(ctx, steward, cZero.ID, strings.Repeat("é", 501)); !errors.Is(err, domain.ErrValidation) {
		t.Fatal("expected ErrValidation for >500 rune cancel reason")
	}
	// Non-expired MaterialsReleased is ignored cleanly
	syncSvc := NewEventSyncService(repos, nil)
	if err := syncSvc.HandleMaterialsReleased(ctx, "forge.materials.v1.released", domain.MaterialsReleasedEvent{
		EventID: uuid.New(), ReservationID: uuid.New(), Expired: false,
	}); err != nil {
		t.Fatalf("non-expired release should be no-op: %v", err)
	}
	// Unknown reservation ID on expired MaterialsReleased is ignored cleanly & uses GetByReservationIDForUpdate
	if err := syncSvc.HandleMaterialsReleased(ctx, "forge.materials.v1.released", domain.MaterialsReleasedEvent{
		EventID: uuid.New(), ReservationID: uuid.New(), Expired: true,
	}); err != nil {
		t.Fatalf("unknown reservation expired release should be no-op: %v", err)
	}
	if repos.getByResForUpdCalls == 0 {
		t.Fatal("expected HandleMaterialsReleased to use GetByReservationIDForUpdate")
	}
}

func TestWave2ReadNoTxBatchingCompensatingReleaseAndTOCTOU(t *testing.T) {
	repos := newFakeRepos()
	var logBuf bytes.Buffer
	logger := slog.New(slog.NewJSONHandler(&logBuf, &slog.HandlerOptions{Level: slog.LevelDebug}))
	mats := &fakeMaterialsClient{}
	svc := NewCommissionService(repos, repos, fakeSmithAdapter{r: repos}, mats, fixedClock{t: time.Now().UTC()}, logger)

	steward := Actor{UserID: uuid.New(), Roles: []domain.Role{domain.RoleSteward}}
	patron := Actor{UserID: uuid.New(), Roles: []domain.Role{domain.RolePatron}}
	smith1, smith2 := uuid.New(), uuid.New()
	matID := uuid.New()
	repos.smiths[smith1] = domain.SmithProjection{IdentityID: smith1, DisplayName: "Celebrimbor", Active: true}
	repos.smiths[smith2] = domain.SmithProjection{IdentityID: smith2, DisplayName: "Telchar", Active: true}

	// 1. ListCommissions uses direct read repos (0 WithinTx calls) and batches smiths via GetByIDs (0 N+1 GetByID calls)
	c1, _ := svc.SubmitCommission(context.Background(), steward, SubmitCommissionInput{
		PatronID: &patron.UserID, Title: "Blade 1", ItemCategory: domain.CategoryBlades,
	})
	c2, _ := svc.SubmitCommission(context.Background(), steward, SubmitCommissionInput{
		PatronID: &patron.UserID, Title: "Blade 2", ItemCategory: domain.CategoryBlades,
	})
	_, _ = svc.AssignSmith(context.Background(), steward, c1.ID, smith1)
	_, _ = svc.AssignSmith(context.Background(), steward, c2.ID, smith2)

	txBefore := repos.withinTxCalls
	getByIDBefore := repos.smithGetByIDCalls
	getByIDsBefore := repos.smithGetByIDsCalls

	list, total, err := svc.ListCommissions(context.Background(), steward, domain.CommissionFilter{})
	if err != nil || total != 2 || len(list) != 2 {
		t.Fatalf("ListCommissions: total=%d len=%d err=%v", total, len(list), err)
	}
	if repos.withinTxCalls != txBefore {
		t.Fatalf("expected 0 WithinTx calls on ListCommissions, got %d", repos.withinTxCalls-txBefore)
	}
	if repos.smithGetByIDCalls != getByIDBefore || repos.smithGetByIDsCalls != getByIDsBefore+1 {
		t.Fatalf("expected single GetByIDs batch call and 0 GetByID calls, got getByID=%d getByIDs=%d",
			repos.smithGetByIDCalls-getByIDBefore, repos.smithGetByIDsCalls-getByIDsBefore)
	}
	for _, item := range list {
		if item.AssignedSmith == nil {
			t.Fatalf("expected AssignedSmith attached for commission %s", item.ID)
		}
	}

	// Read endpoints: GetCommission, ListProjectedSmiths, CheckCommissionMaterials do NOT open a write TX
	if _, err := svc.GetCommission(context.Background(), steward, c1.ID); err != nil {
		t.Fatalf("GetCommission: %v", err)
	}
	if _, err := svc.ListProjectedSmiths(context.Background(), steward, domain.SmithProjectionFilter{}); err != nil {
		t.Fatalf("ListProjectedSmiths: %v", err)
	}
	if _, err := svc.CheckCommissionMaterials(context.Background(), steward, c1.ID, nil); err != nil {
		t.Fatalf("CheckCommissionMaterials: %v", err)
	}
	if repos.withinTxCalls != txBefore {
		t.Fatalf("expected 0 WithinTx calls across all read operations, got %d", repos.withinTxCalls-txBefore)
	}

	// 2. ApproveCommission compensating release survives cancelled caller context via context.WithoutCancel
	cComp, _ := svc.SubmitCommission(context.Background(), steward, SubmitCommissionInput{
		Title:             "Compensated Crown",
		ItemCategory:      domain.CategoryJewelry,
		RequiredMaterials: []domain.MaterialRequirement{{MaterialID: matID, Quantity: 2}},
	})
	reqCtx, cancelReq := context.WithCancel(context.Background())
	mats.onReserve = func() {
		// Simulate client disconnecting right after ReserveMaterials succeeded, before DB commit fails.
		cancelReq()
	}
	repos.failUpdate = true
	mats.releaseErr = errors.New("transient release err")
	if _, err := svc.ApproveCommission(reqCtx, steward, cComp.ID, ApproveCommissionInput{}); err == nil {
		t.Fatal("expected ApproveCommission to fail when DB update fails")
	}
	if mats.lastReleaseCtxErr != nil {
		t.Fatalf("expected compensating release ctx to be non-cancelled (WithoutCancel), got %v", mats.lastReleaseCtxErr)
	}
	mats.onReserve = nil
	mats.releaseErr = nil
	repos.failUpdate = false

	// 3. CancelCommission patron TOCTOU re-check inside final FOR UPDATE TX
	cToctou, _ := svc.SubmitCommission(context.Background(), patron, SubmitCommissionInput{
		Title:        "TOCTOU Dagger",
		ItemCategory: domain.CategoryBlades,
	})
	repos.onGetByIDForUpdate = func(c domain.Commission) domain.Commission {
		// Simulate a concurrent manager approval between pre-check and FOR UPDATE lock.
		c.Status = domain.StatusApproved
		return c
	}
	if _, err := svc.CancelCommission(context.Background(), patron, cToctou.ID, "changed mind"); !errors.Is(err, domain.ErrForbidden) {
		t.Fatalf("expected ErrForbidden on patron TOCTOU cancel, got %v", err)
	}
	repos.onGetByIDForUpdate = nil

	// 4. StartCommission & CancelCommission log ERROR for manual reconciliation if DB commit fails after gRPC side effect
	cStart, _ := svc.SubmitCommission(context.Background(), steward, SubmitCommissionInput{
		Title:             "Reconcile Start",
		ItemCategory:      domain.CategoryBlades,
		RequiredMaterials: []domain.MaterialRequirement{{MaterialID: matID, Quantity: 1}},
	})
	cStart, err = svc.ApproveCommission(context.Background(), steward, cStart.ID, ApproveCommissionInput{AssignedSmithID: &smith1})
	if err != nil {
		t.Fatalf("approve cStart: %v", err)
	}
	logBuf.Reset()
	repos.failUpdate = true
	if _, err := svc.StartCommission(context.Background(), steward, cStart.ID); err == nil {
		t.Fatal("expected StartCommission DB error")
	}
	if !strings.Contains(logBuf.String(), "manual reconciliation required") || !strings.Contains(logBuf.String(), cStart.ReservationID.String()) {
		t.Fatalf("expected ERROR reconciliation log for StartCommission, got %s", logBuf.String())
	}

	logBuf.Reset()
	if _, err := svc.CancelCommission(context.Background(), steward, cStart.ID, ""); err == nil {
		t.Fatal("expected CancelCommission DB error")
	}
	if !strings.Contains(logBuf.String(), "manual reconciliation required") || !strings.Contains(logBuf.String(), cStart.ReservationID.String()) {
		t.Fatalf("expected ERROR reconciliation log for CancelCommission, got %s", logBuf.String())
	}
	repos.failUpdate = false

	// 5. Context helpers & SystemClock
	if (SystemClock{}).Now().IsZero() {
		t.Fatal("expected non-zero SystemClock.Now()")
	}
	ctxWithToken := WithBearerToken(WithActor(context.Background(), steward), "tok-123")
	if gotTok := BearerTokenFromContext(ctxWithToken); gotTok != "tok-123" {
		t.Fatalf("expected tok-123, got %q", gotTok)
	}
	if gotTok := BearerTokenFromContext(context.Background()); gotTok != "" {
		t.Fatalf("expected empty token from blank ctx, got %q", gotTok)
	}
	if a, ok := ActorFromContext(ctxWithToken); !ok || a.UserID != steward.UserID {
		t.Fatalf("expected actor from ctx, got %+v ok=%v", a, ok)
	}
}
