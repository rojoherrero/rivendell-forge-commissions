package http

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	stdhttp "net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/rojoherrero/rivendell-forge-commissions/internal/app"
	"github.com/rojoherrero/rivendell-forge-commissions/internal/domain"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
)

type fakeVerifier struct {
	actor app.Actor
	err   error
}

func (f fakeVerifier) VerifyAccessToken(context.Context, string) (app.Actor, error) {
	return f.actor, f.err
}

type fakeUseCases struct {
	commission domain.Commission
	smiths     []domain.SmithProjection
	avail      app.MaterialsAvailabilityResult
	err        error
	panicNow   bool
}

func (f *fakeUseCases) SubmitCommission(context.Context, app.Actor, app.SubmitCommissionInput) (domain.Commission, error) {
	return f.commission, f.err
}
func (f *fakeUseCases) GetCommission(context.Context, app.Actor, uuid.UUID) (domain.Commission, error) {
	if f.panicNow {
		panic("kaboom")
	}
	return f.commission, f.err
}
func (f *fakeUseCases) ListCommissions(context.Context, app.Actor, domain.CommissionFilter) ([]domain.Commission, int, error) {
	return []domain.Commission{f.commission}, 1, f.err
}
func (f *fakeUseCases) ListProjectedSmiths(context.Context, app.Actor, domain.SmithProjectionFilter) ([]domain.SmithProjection, error) {
	return f.smiths, f.err
}
func (f *fakeUseCases) CheckCommissionMaterials(context.Context, app.Actor, uuid.UUID, []domain.MaterialRequirement) (app.MaterialsAvailabilityResult, error) {
	return f.avail, f.err
}
func (f *fakeUseCases) ApproveCommission(context.Context, app.Actor, uuid.UUID, app.ApproveCommissionInput) (domain.Commission, error) {
	return f.commission, f.err
}
func (f *fakeUseCases) AssignSmith(context.Context, app.Actor, uuid.UUID, uuid.UUID) (domain.Commission, error) {
	return f.commission, f.err
}
func (f *fakeUseCases) StartCommission(context.Context, app.Actor, uuid.UUID) (domain.Commission, error) {
	return f.commission, f.err
}
func (f *fakeUseCases) CompleteCommission(context.Context, app.Actor, uuid.UUID, string) (domain.Commission, error) {
	return f.commission, f.err
}
func (f *fakeUseCases) CancelCommission(context.Context, app.Actor, uuid.UUID, string) (domain.Commission, error) {
	return f.commission, f.err
}

func TestHTTPHandlersAndErrorMapping(t *testing.T) {
	cid, sid, mid := uuid.New(), uuid.New(), uuid.New()
	now := time.Now().UTC()
	uc := &fakeUseCases{
		commission: domain.Commission{
			ID: cid, PatronID: uuid.New(), Title: "Anduril", ItemCategory: domain.CategoryBlades,
			Priority: domain.PriorityRoyal, Status: domain.StatusApproved,
			RequiredMaterials: []domain.MaterialRequirement{{MaterialID: mid, Quantity: 1}},
			AssignedSmithID:   &sid,
			AssignedSmith:     &domain.SmithProjection{IdentityID: sid, DisplayName: "Celebrimbor", Rank: "master", Availability: "unavailable", Active: false, UpdatedAt: now},
			ReservationStatus: domain.ReservationReserved, QuotedCurrency: "silver_pieces",
			CreatedBy: uuid.New(), CreatedAt: now, UpdatedAt: now,
		},
		smiths: []domain.SmithProjection{{IdentityID: sid, DisplayName: "Celebrimbor", Rank: "master", Availability: "available", Active: true, UpdatedAt: now}},
		avail:  app.MaterialsAvailabilityResult{AllSufficient: true, Items: []app.MaterialsAvailabilityItem{{MaterialID: mid, RequestedQuantity: 1, AvailableQuantity: 10, Sufficient: true, Found: true}}},
	}

	var logBuf bytes.Buffer
	logger := slog.New(slog.NewJSONHandler(&logBuf, &slog.HandlerOptions{Level: slog.LevelDebug}))

	readyErr := error(nil)
	srv := NewServer(uc, fakeVerifier{actor: app.Actor{UserID: uuid.New(), Roles: []domain.Role{domain.RoleSteward}}}, func(context.Context) error { return readyErr }, logger)
	h := srv.Handler()

	doReq := func(method, path, body string, auth bool) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, path, bytes.NewBufferString(body))
		req.Header.Set("X-Request-Id", "req-test-1")
		if auth {
			req.Header.Set("Authorization", "Bearer valid-jwt")
		}
		rr := httptest.NewRecorder()
		h.ServeHTTP(rr, req)
		return rr
	}

	if rr := doReq("GET", "/healthz", "", false); rr.Code != 200 {
		t.Fatalf("/healthz: %d", rr.Code)
	}
	if rr := doReq("GET", "/readyz", "", false); rr.Code != 200 {
		t.Fatalf("/readyz ok: %d", rr.Code)
	}

	// /readyz error redaction: returns generic message, logs internal error via WarnContext
	logBuf.Reset()
	readyErr = errors.New("postgres password auth failed")
	rrReady := doReq("GET", "/readyz", "", false)
	if rrReady.Code != 503 {
		t.Fatalf("/readyz fail: %d", rrReady.Code)
	}
	if strings.Contains(rrReady.Body.String(), "postgres") || !strings.Contains(rrReady.Body.String(), "service dependencies not ready") {
		t.Fatalf("expected redacted /readyz body, got %s", rrReady.Body.String())
	}
	if !strings.Contains(logBuf.String(), "readiness check failed") || !strings.Contains(logBuf.String(), "postgres password auth failed") {
		t.Fatalf("expected internal warn log for /readyz failure, got %s", logBuf.String())
	}
	readyErr = nil

	// Unauthenticated -> 401
	if rr := doReq("GET", "/v1/commissions", "", false); rr.Code != 401 {
		t.Fatalf("expected 401, got %d", rr.Code)
	}

	// Happy paths across all endpoints
	if rr := doReq("POST", "/v1/commissions", `{"title":"Anduril","item_category":"blades"}`, true); rr.Code != 201 {
		t.Fatalf("POST /v1/commissions: %d %s", rr.Code, rr.Body.String())
	}
	if rr := doReq("GET", "/v1/commissions?status=approved&item_category=blades&priority=royal&limit=10&offset=0", "", true); rr.Code != 200 {
		t.Fatalf("GET /v1/commissions: %d", rr.Code)
	}
	rrGet := doReq("GET", "/v1/commissions/"+cid.String(), "", true)
	if rrGet.Code != 200 || rrGet.Header().Get("X-Request-Id") != "req-test-1" {
		t.Fatalf("GET by id: %d", rrGet.Code)
	}
	var dto commissionDTO
	_ = json.Unmarshal(rrGet.Body.Bytes(), &dto)
	if dto.AssignedSmithActive == nil || *dto.AssignedSmithActive != false {
		t.Fatalf("expected assigned_smith_active=false warning field, got %+v", dto.AssignedSmithActive)
	}

	if rr := doReq("GET", "/v1/commissions/smiths?active=true&specialty=blades", "", true); rr.Code != 200 {
		t.Fatalf("GET /v1/commissions/smiths: %d", rr.Code)
	}
	if rr := doReq("POST", "/v1/commissions/"+cid.String()+"/check-materials", `{}`, true); rr.Code != 200 {
		t.Fatalf("check-materials: %d", rr.Code)
	}
	if rr := doReq("POST", "/v1/commissions/"+cid.String()+"/approve", `{"quoted_amount":500}`, true); rr.Code != 200 {
		t.Fatalf("approve: %d", rr.Code)
	}
	if rr := doReq("POST", "/v1/commissions/"+cid.String()+"/assign", `{"assigned_smith_id":"`+sid.String()+`"}`, true); rr.Code != 200 {
		t.Fatalf("assign: %d", rr.Code)
	}
	if rr := doReq("POST", "/v1/commissions/"+cid.String()+"/start", ``, true); rr.Code != 200 {
		t.Fatalf("start: %d", rr.Code)
	}
	if rr := doReq("POST", "/v1/commissions/"+cid.String()+"/complete", `{"completion_notes":"done"}`, true); rr.Code != 200 {
		t.Fatalf("complete: %d", rr.Code)
	}
	if rr := doReq("POST", "/v1/commissions/"+cid.String()+"/cancel", `{"reason":"no"}`, true); rr.Code != 200 {
		t.Fatalf("cancel: %d", rr.Code)
	}

	// Trailing JSON token rejection on both required and optional decoders
	if rr := doReq("POST", "/v1/commissions", `{"title":"Anduril","item_category":"blades"}{"extra":1}`, true); rr.Code != 400 {
		t.Fatalf("expected 400 on trailing JSON for required body, got %d", rr.Code)
	}
	if rr := doReq("POST", "/v1/commissions/"+cid.String()+"/approve", `{"quoted_amount":10}{"extra":1}`, true); rr.Code != 400 {
		t.Fatalf("expected 400 on trailing JSON for optional body, got %d", rr.Code)
	}
	// Direct nil-body checks for decodeOptionalJSON and decodeRequiredJSON
	var optTarget approveCommissionRequest
	if err := decodeOptionalJSON(&stdhttp.Request{}, &optTarget); err != nil {
		t.Fatalf("expected nil body allowed in decodeOptionalJSON, got %v", err)
	}
	if err := decodeRequiredJSON(&stdhttp.Request{}, &optTarget); err == nil {
		t.Fatal("expected error for nil body in decodeRequiredJSON")
	}

	// Validation & domain error status codes + 500 error logging
	if rr := doReq("GET", "/v1/commissions/not-a-uuid", "", true); rr.Code != 400 {
		t.Fatalf("expected 400 on bad uuid, got %d", rr.Code)
	}
	for _, tc := range []struct {
		err  error
		code int
	}{
		{domain.ErrValidation, stdhttp.StatusBadRequest},
		{domain.ErrForbidden, stdhttp.StatusForbidden},
		{domain.ErrNotFound, stdhttp.StatusNotFound},
		{domain.ErrConflict, stdhttp.StatusConflict},
		{domain.ErrUpstreamFailure, stdhttp.StatusBadGateway},
		{errors.New("unexpected db boom"), stdhttp.StatusInternalServerError},
	} {
		logBuf.Reset()
		uc.err = tc.err
		rr := doReq("GET", "/v1/commissions/"+cid.String(), "", true)
		if rr.Code != tc.code {
			t.Fatalf("err %v: expected %d, got %d", tc.err, tc.code, rr.Code)
		}
		if tc.code == stdhttp.StatusInternalServerError {
			if !strings.Contains(logBuf.String(), "internal server error") || !strings.Contains(logBuf.String(), "unexpected db boom") {
				t.Fatalf("expected 500 error logged internally, got %s", logBuf.String())
			}
		}
	}

	// Panic recovery -> 500
	uc.err = nil
	uc.panicNow = true
	if rr := doReq("GET", "/v1/commissions/"+cid.String(), "", true); rr.Code != 500 {
		t.Fatalf("expected 500 on panic recovery, got %d", rr.Code)
	}

	// Validation error branches across query params & write handlers
	uc.panicNow = false
	for _, path := range []string{
		"/v1/commissions?status=bad",
		"/v1/commissions?item_category=bad",
		"/v1/commissions?priority=bad",
		"/v1/commissions?assigned_smith_id=bad",
		"/v1/commissions?patron_id=bad",
		"/v1/commissions?limit=999",
		"/v1/commissions?offset=-1",
		"/v1/commissions/smiths?active=maybe",
		"/v1/commissions/smiths?specialty=bad",
	} {
		if rr := doReq("GET", path, "", true); rr.Code != 400 {
			t.Fatalf("GET %s: expected 400, got %d", path, rr.Code)
		}
	}
	for _, tc := range []struct{ path, body string }{
		{"/v1/commissions", "{bad"},
		{"/v1/commissions/bad-id/check-materials", "{}"},
		{"/v1/commissions/" + cid.String() + "/check-materials", "{bad"},
		{"/v1/commissions/bad-id/approve", "{}"},
		{"/v1/commissions/" + cid.String() + "/approve", "{bad"},
		{"/v1/commissions/bad-id/assign", "{}"},
		{"/v1/commissions/" + cid.String() + "/assign", "{bad"},
		{"/v1/commissions/bad-id/start", ""},
		{"/v1/commissions/bad-id/complete", "{}"},
		{"/v1/commissions/" + cid.String() + "/complete", "{bad"},
		{"/v1/commissions/bad-id/cancel", "{}"},
		{"/v1/commissions/" + cid.String() + "/cancel", "{bad"},
	} {
		if rr := doReq("POST", tc.path, tc.body, true); rr.Code != 400 {
			t.Fatalf("POST %s: expected 400, got %d", tc.path, rr.Code)
		}
	}

	// UseCase error propagation on write handlers & smiths list
	uc.err = domain.ErrConflict
	for _, path := range []string{
		"/v1/commissions",
		"/v1/commissions/" + cid.String() + "/check-materials",
		"/v1/commissions/" + cid.String() + "/approve",
		"/v1/commissions/" + cid.String() + "/assign",
		"/v1/commissions/" + cid.String() + "/start",
		"/v1/commissions/" + cid.String() + "/complete",
		"/v1/commissions/" + cid.String() + "/cancel",
	} {
		body := `{"assigned_smith_id":"` + sid.String() + `"}`
		if path == "/v1/commissions" {
			body = `{"title":"X","item_category":"blades"}`
		} else if path != "/v1/commissions/"+cid.String()+"/assign" {
			body = `{}`
		}
		if rr := doReq("POST", path, body, true); rr.Code != 409 {
			t.Fatalf("POST %s with conflict: expected 409, got %d", path, rr.Code)
		}
	}
	if rr := doReq("GET", "/v1/commissions", "", true); rr.Code != 409 {
		t.Fatalf("GET /v1/commissions conflict: %d", rr.Code)
	}
	if rr := doReq("GET", "/v1/commissions/smiths", "", true); rr.Code != 409 {
		t.Fatalf("GET /v1/commissions/smiths conflict: %d", rr.Code)
	}

	// Cover generated X-Request-Id, required_materials DTO parsing, and verifier error -> 401
	uc.err = nil
	reqNoID := httptest.NewRequest("POST", "/v1/commissions/"+cid.String()+"/check-materials", bytes.NewBufferString(`{"required_materials":[{"material_id":"`+mid.String()+`","quantity":2}]}`))
	reqNoID.Header.Set("Authorization", "Bearer valid-jwt")
	rrNoID := httptest.NewRecorder()
	h.ServeHTTP(rrNoID, reqNoID)
	if rrNoID.Code != 200 || rrNoID.Header().Get("X-Request-Id") == "" {
		t.Fatalf("expected generated X-Request-Id and 200, got code=%d id=%q", rrNoID.Code, rrNoID.Header().Get("X-Request-Id"))
	}
	if rr := doReq("POST", "/v1/commissions/"+cid.String()+"/approve", `{"required_materials":[{"material_id":"`+mid.String()+`","quantity":2}]}`, true); rr.Code != 200 {
		t.Fatalf("approve with materials: %d", rr.Code)
	}
	if rr := doReq("GET", "/v1/commissions?assigned_smith_id="+sid.String()+"&patron_id="+cid.String(), "", true); rr.Code != 200 {
		t.Fatalf("list with uuid filters: %d", rr.Code)
	}

	failAuthSrv := NewServer(uc, fakeVerifier{err: domain.ErrUnauthorized}, nil, nil).Handler()
	reqBadTok := httptest.NewRequest("GET", "/v1/commissions", nil)
	reqBadTok.Header.Set("Authorization", "Bearer bad-jwt")
	rrBadTok := httptest.NewRecorder()
	failAuthSrv.ServeHTTP(rrBadTok, reqBadTok)
	if rrBadTok.Code != 401 {
		t.Fatalf("expected 401 on verifier failure, got %d", rrBadTok.Code)
	}
}

func TestTracingRoutePatternCardinalityAndRequestID(t *testing.T) {
	sr := tracetest.NewSpanRecorder()
	tp := sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(sr))
	defer func() { _ = tp.Shutdown(context.Background()) }()
	prev := otel.GetTracerProvider()
	otel.SetTracerProvider(tp)
	defer otel.SetTracerProvider(prev)

	cid := uuid.New()
	uc := &fakeUseCases{commission: domain.Commission{ID: cid, CreatedAt: time.Now().UTC(), UpdatedAt: time.Now().UTC()}}
	h := NewServer(uc, fakeVerifier{actor: app.Actor{UserID: uuid.New(), Roles: []domain.Role{domain.RoleSteward}}}, nil, nil).Handler()

	// Health endpoint excluded
	reqH := httptest.NewRequest("GET", "/healthz", nil)
	h.ServeHTTP(httptest.NewRecorder(), reqH)
	if len(sr.Ended()) != 0 {
		t.Fatalf("expected /healthz excluded from tracing, got %d spans", len(sr.Ended()))
	}

	// Dynamic UUID route -> span name uses route pattern, not UUID!
	req := httptest.NewRequest("GET", "/v1/commissions/"+cid.String(), nil)
	req.Header.Set("Authorization", "Bearer tok")
	req.Header.Set("X-Request-Id", "req-trace-42")
	rr := httptest.NewRecorder()
	h.ServeHTTP(rr, req)
	if rr.Code != 200 {
		t.Fatalf("expected 200, got %d", rr.Code)
	}

	ended := sr.Ended()
	if len(ended) != 1 {
		t.Fatalf("expected 1 ended span, got %d", len(ended))
	}
	span := ended[0]
	wantName := "GET /v1/commissions/{commission_id}"
	if span.Name() != wantName {
		t.Fatalf("expected span name %q, got %q", wantName, span.Name())
	}
	attrMap := map[attribute.Key]attribute.Value{}
	for _, a := range span.Attributes() {
		attrMap[a.Key] = a.Value
	}
	if attrMap["http.route"].AsString() != "/v1/commissions/{commission_id}" {
		t.Fatalf("expected http.route pattern, got %q", attrMap["http.route"].AsString())
	}
	if attrMap["forge.request_id"].AsString() != "req-trace-42" {
		t.Fatalf("expected forge.request_id=req-trace-42, got %q", attrMap["forge.request_id"].AsString())
	}

	// 500 sets span status to Error
	uc.err = errors.New("boom")
	req500 := httptest.NewRequest("GET", "/v1/commissions/"+cid.String(), nil)
	req500.Header.Set("Authorization", "Bearer tok")
	h.ServeHTTP(httptest.NewRecorder(), req500)
	ended = sr.Ended()
	if len(ended) != 2 || ended[1].Status().Code != codes.Error {
		t.Fatalf("expected error status on 500 span, got %+v", ended[len(ended)-1].Status())
	}

	// routeFromPattern fallback when pattern has no space
	if got := routeFromPattern("/v1/commissions"); got != "/v1/commissions" {
		t.Fatalf("unexpected routeFromPattern without method: %q", got)
	}
}
