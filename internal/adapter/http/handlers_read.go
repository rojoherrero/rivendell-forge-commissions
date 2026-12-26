package http

import (
	"fmt"
	stdhttp "net/http"
	"strconv"
	"strings"

	"github.com/google/uuid"
	"github.com/rojoherrero/rivendell-forge-commissions/internal/app"
	"github.com/rojoherrero/rivendell-forge-commissions/internal/domain"
)

func (s *Server) handleHealthz(w stdhttp.ResponseWriter, _ *stdhttp.Request) {
	writeJSON(w, stdhttp.StatusOK, healthResponse{Status: "ok"})
}

func (s *Server) handleReadyz(w stdhttp.ResponseWriter, r *stdhttp.Request) {
	if s.readyCheck != nil {
		if err := s.readyCheck(r.Context()); err != nil {
			s.logger.WarnContext(r.Context(), "readiness check failed", "err", err)
			writeJSON(w, stdhttp.StatusServiceUnavailable, errorResponse{
				Code:      "not_ready",
				Message:   "service dependencies not ready",
				RequestID: app.CorrelationIDFromContext(r.Context()),
			})
			return
		}
	}
	writeJSON(w, stdhttp.StatusOK, healthResponse{Status: "ok"})
}

func (s *Server) handleGetCommission(w stdhttp.ResponseWriter, r *stdhttp.Request) {
	actor, _ := app.ActorFromContext(r.Context())
	id, err := uuid.Parse(r.PathValue("commission_id"))
	if err != nil {
		s.writeDomainError(w, r, fmt.Errorf("%w: invalid commission_id", domain.ErrValidation))
		return
	}
	c, err := s.useCases.GetCommission(r.Context(), actor, id)
	if err != nil {
		s.writeDomainError(w, r, err)
		return
	}
	writeJSON(w, stdhttp.StatusOK, toCommissionDTO(c))
}

func (s *Server) handleListCommissions(w stdhttp.ResponseWriter, r *stdhttp.Request) {
	actor, _ := app.ActorFromContext(r.Context())
	q := r.URL.Query()
	filter := domain.CommissionFilter{Limit: 50, Offset: 0}

	if raw := strings.TrimSpace(q.Get("status")); raw != "" {
		st := domain.Status(raw)
		if !st.Valid() {
			s.writeDomainError(w, r, fmt.Errorf("%w: invalid status filter %q", domain.ErrValidation, raw))
			return
		}
		filter.Status = st
	}
	if raw := strings.TrimSpace(q.Get("item_category")); raw != "" {
		cat := domain.ItemCategory(raw)
		if !cat.Valid() {
			s.writeDomainError(w, r, fmt.Errorf("%w: invalid item_category filter %q", domain.ErrValidation, raw))
			return
		}
		filter.ItemCategory = cat
	}
	if raw := strings.TrimSpace(q.Get("priority")); raw != "" {
		p := domain.Priority(raw)
		if !p.Valid() {
			s.writeDomainError(w, r, fmt.Errorf("%w: invalid priority filter %q", domain.ErrValidation, raw))
			return
		}
		filter.Priority = p
	}
	if raw := strings.TrimSpace(q.Get("assigned_smith_id")); raw != "" {
		id, err := uuid.Parse(raw)
		if err != nil {
			s.writeDomainError(w, r, fmt.Errorf("%w: invalid assigned_smith_id", domain.ErrValidation))
			return
		}
		filter.AssignedSmithID = &id
	}
	if raw := strings.TrimSpace(q.Get("patron_id")); raw != "" {
		id, err := uuid.Parse(raw)
		if err != nil {
			s.writeDomainError(w, r, fmt.Errorf("%w: invalid patron_id", domain.ErrValidation))
			return
		}
		filter.PatronID = &id
	}
	if raw := strings.TrimSpace(q.Get("limit")); raw != "" {
		v, err := strconv.Atoi(raw)
		if err != nil || v < 1 || v > 100 {
			s.writeDomainError(w, r, fmt.Errorf("%w: limit must be 1..100", domain.ErrValidation))
			return
		}
		filter.Limit = v
	}
	if raw := strings.TrimSpace(q.Get("offset")); raw != "" {
		v, err := strconv.Atoi(raw)
		if err != nil || v < 0 {
			s.writeDomainError(w, r, fmt.Errorf("%w: offset must be >= 0", domain.ErrValidation))
			return
		}
		filter.Offset = v
	}

	items, total, err := s.useCases.ListCommissions(r.Context(), actor, filter)
	if err != nil {
		s.writeDomainError(w, r, err)
		return
	}
	dtos := make([]commissionDTO, 0, len(items))
	for _, c := range items {
		dtos = append(dtos, toCommissionDTO(c))
	}
	writeJSON(w, stdhttp.StatusOK, commissionListResponse{
		Items:  dtos,
		Total:  total,
		Limit:  filter.Limit,
		Offset: filter.Offset,
	})
}

func (s *Server) handleListProjectedSmiths(w stdhttp.ResponseWriter, r *stdhttp.Request) {
	actor, _ := app.ActorFromContext(r.Context())
	q := r.URL.Query()
	filter := domain.SmithProjectionFilter{
		Availability: strings.TrimSpace(q.Get("availability")),
		Rank:         strings.TrimSpace(q.Get("rank")),
	}
	if raw := strings.TrimSpace(q.Get("active")); raw != "" {
		b, err := strconv.ParseBool(raw)
		if err != nil {
			s.writeDomainError(w, r, fmt.Errorf("%w: active must be boolean", domain.ErrValidation))
			return
		}
		filter.Active = &b
	}
	if raw := strings.TrimSpace(q.Get("specialty")); raw != "" {
		cat := domain.ItemCategory(raw)
		if !cat.Valid() {
			s.writeDomainError(w, r, fmt.Errorf("%w: invalid specialty %q", domain.ErrValidation, raw))
			return
		}
		filter.Specialty = cat
	}

	items, err := s.useCases.ListProjectedSmiths(r.Context(), actor, filter)
	if err != nil {
		s.writeDomainError(w, r, err)
		return
	}
	dtos := make([]projectedSmithDTO, 0, len(items))
	for _, sp := range items {
		dtos = append(dtos, toProjectedSmithDTO(sp))
	}
	writeJSON(w, stdhttp.StatusOK, projectedSmithListResponse{
		Items: dtos,
		Total: len(dtos),
	})
}
