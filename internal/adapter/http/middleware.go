package http

import (
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	stdhttp "net/http"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/rojoherrero/rivendell-forge-commissions/internal/app"
	"github.com/rojoherrero/rivendell-forge-commissions/internal/domain"
)

const headerRequestID = "X-Request-Id"

type statusRecorder struct {
	stdhttp.ResponseWriter
	status int
}

func (r *statusRecorder) WriteHeader(code int) {
	r.status = code
	r.ResponseWriter.WriteHeader(code)
}

func withRequestID(next stdhttp.Handler) stdhttp.Handler {
	return stdhttp.HandlerFunc(func(w stdhttp.ResponseWriter, r *stdhttp.Request) {
		reqID := strings.TrimSpace(r.Header.Get(headerRequestID))
		if reqID == "" {
			reqID = uuid.NewString()
		}
		w.Header().Set(headerRequestID, reqID)
		ctx := app.WithCorrelationID(r.Context(), reqID)
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

func withRequestLogging(logger *slog.Logger, next stdhttp.Handler) stdhttp.Handler {
	return stdhttp.HandlerFunc(func(w stdhttp.ResponseWriter, r *stdhttp.Request) {
		start := time.Now()
		rec := &statusRecorder{ResponseWriter: w, status: stdhttp.StatusOK}
		next.ServeHTTP(rec, r)
		if r.URL.Path == "/healthz" || r.URL.Path == "/readyz" {
			return
		}
		logger.InfoContext(r.Context(), "http request",
			"method", r.Method,
			"path", r.URL.Path,
			"status", rec.status,
			"duration_ms", time.Since(start).Milliseconds(),
			"request_id", app.CorrelationIDFromContext(r.Context()),
		)
	})
}

func withRecovery(logger *slog.Logger, next stdhttp.Handler) stdhttp.Handler {
	return stdhttp.HandlerFunc(func(w stdhttp.ResponseWriter, r *stdhttp.Request) {
		defer func() {
			if rec := recover(); rec != nil {
				logger.ErrorContext(r.Context(), "panic recovered", "panic", rec)
				writeJSON(w, stdhttp.StatusInternalServerError, errorResponse{
					Code:      "internal_error",
					Message:   "internal server error",
					RequestID: app.CorrelationIDFromContext(r.Context()),
				})
			}
		}()
		next.ServeHTTP(w, r)
	})
}

func (s *Server) requireAuth(next stdhttp.HandlerFunc) stdhttp.HandlerFunc {
	return func(w stdhttp.ResponseWriter, r *stdhttp.Request) {
		authz := strings.TrimSpace(r.Header.Get("Authorization"))
		if !strings.HasPrefix(authz, "Bearer ") {
			s.writeDomainError(w, r, domain.ErrUnauthorized)
			return
		}
		rawToken := strings.TrimSpace(strings.TrimPrefix(authz, "Bearer "))
		actor, err := s.verifier.VerifyAccessToken(r.Context(), rawToken)
		if err != nil {
			s.writeDomainError(w, r, domain.ErrUnauthorized)
			return
		}
		ctx := app.WithActor(r.Context(), actor)
		ctx = app.WithBearerToken(ctx, rawToken)
		next(w, r.WithContext(ctx))
	}
}

func writeJSON(w stdhttp.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(payload)
}

func (s *Server) writeDomainError(w stdhttp.ResponseWriter, r *stdhttp.Request, err error) {
	reqID := app.CorrelationIDFromContext(r.Context())
	switch {
	case errors.Is(err, domain.ErrValidation):
		writeJSON(w, stdhttp.StatusBadRequest, errorResponse{Code: "validation_error", Message: err.Error(), RequestID: reqID})
	case errors.Is(err, domain.ErrUnauthorized):
		writeJSON(w, stdhttp.StatusUnauthorized, errorResponse{Code: "unauthorized", Message: "invalid or missing bearer token", RequestID: reqID})
	case errors.Is(err, domain.ErrForbidden):
		writeJSON(w, stdhttp.StatusForbidden, errorResponse{Code: "forbidden", Message: err.Error(), RequestID: reqID})
	case errors.Is(err, domain.ErrNotFound):
		writeJSON(w, stdhttp.StatusNotFound, errorResponse{Code: "not_found", Message: err.Error(), RequestID: reqID})
	case errors.Is(err, domain.ErrInvalidTransition), errors.Is(err, domain.ErrConflict):
		writeJSON(w, stdhttp.StatusConflict, errorResponse{Code: "conflict", Message: err.Error(), RequestID: reqID})
	case errors.Is(err, domain.ErrUpstreamFailure):
		writeJSON(w, stdhttp.StatusBadGateway, errorResponse{Code: "upstream_error", Message: err.Error(), RequestID: reqID})
	default:
		s.logger.ErrorContext(r.Context(), "internal server error",
			"method", r.Method,
			"path", r.URL.Path,
			"request_id", reqID,
			"err", err,
		)
		writeJSON(w, stdhttp.StatusInternalServerError, errorResponse{Code: "internal_error", Message: "internal server error", RequestID: reqID})
	}
}

func decodeOptionalJSON(r *stdhttp.Request, dst any) error {
	if r.Body == nil {
		return nil
	}
	dec := json.NewDecoder(io.LimitReader(r.Body, 1<<20))
	dec.DisallowUnknownFields()
	if err := dec.Decode(dst); err != nil {
		if errors.Is(err, io.EOF) {
			return nil
		}
		return err
	}
	if err := dec.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		return errors.New("request body must contain a single JSON value")
	}
	return nil
}

func decodeRequiredJSON(r *stdhttp.Request, dst any) error {
	if r.Body == nil {
		return errors.New("request body is required")
	}
	dec := json.NewDecoder(io.LimitReader(r.Body, 1<<20))
	dec.DisallowUnknownFields()
	if err := dec.Decode(dst); err != nil {
		return err
	}
	if err := dec.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		return errors.New("request body must contain a single JSON value")
	}
	return nil
}
