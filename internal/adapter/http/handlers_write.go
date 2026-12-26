package http

import (
	"fmt"
	stdhttp "net/http"

	"github.com/google/uuid"
	"github.com/rojoherrero/rivendell-forge-commissions/internal/app"
	"github.com/rojoherrero/rivendell-forge-commissions/internal/domain"
)

func (s *Server) handleSubmitCommission(w stdhttp.ResponseWriter, r *stdhttp.Request) {
	actor, _ := app.ActorFromContext(r.Context())
	var req submitCommissionRequest
	if err := decodeRequiredJSON(r, &req); err != nil {
		s.writeDomainError(w, r, fmt.Errorf("%w: %v", domain.ErrValidation, err))
		return
	}
	c, err := s.useCases.SubmitCommission(r.Context(), actor, app.SubmitCommissionInput{
		PatronID:          req.PatronID,
		Title:             req.Title,
		Description:       req.Description,
		ItemCategory:      req.ItemCategory,
		Priority:          req.Priority,
		RequiredMaterials: fromMaterialDTOs(req.RequiredMaterials),
	})
	if err != nil {
		s.writeDomainError(w, r, err)
		return
	}
	writeJSON(w, stdhttp.StatusCreated, toCommissionDTO(c))
}

func (s *Server) handleCheckMaterials(w stdhttp.ResponseWriter, r *stdhttp.Request) {
	actor, _ := app.ActorFromContext(r.Context())
	id, err := uuid.Parse(r.PathValue("commission_id"))
	if err != nil {
		s.writeDomainError(w, r, fmt.Errorf("%w: invalid commission_id", domain.ErrValidation))
		return
	}
	var req checkMaterialsRequest
	if err := decodeOptionalJSON(r, &req); err != nil {
		s.writeDomainError(w, r, fmt.Errorf("%w: %v", domain.ErrValidation, err))
		return
	}
	var override []domain.MaterialRequirement
	if req.RequiredMaterials != nil {
		override = fromMaterialDTOs(*req.RequiredMaterials)
	}
	res, err := s.useCases.CheckCommissionMaterials(r.Context(), actor, id, override)
	if err != nil {
		s.writeDomainError(w, r, err)
		return
	}
	writeJSON(w, stdhttp.StatusOK, toCheckMaterialsResponse(res))
}

func (s *Server) handleApproveCommission(w stdhttp.ResponseWriter, r *stdhttp.Request) {
	actor, _ := app.ActorFromContext(r.Context())
	id, err := uuid.Parse(r.PathValue("commission_id"))
	if err != nil {
		s.writeDomainError(w, r, fmt.Errorf("%w: invalid commission_id", domain.ErrValidation))
		return
	}
	var req approveCommissionRequest
	if err := decodeOptionalJSON(r, &req); err != nil {
		s.writeDomainError(w, r, fmt.Errorf("%w: %v", domain.ErrValidation, err))
		return
	}
	var mats *[]domain.MaterialRequirement
	if req.RequiredMaterials != nil {
		converted := fromMaterialDTOs(*req.RequiredMaterials)
		mats = &converted
	}
	c, err := s.useCases.ApproveCommission(r.Context(), actor, id, app.ApproveCommissionInput{
		RequiredMaterials:     mats,
		QuotedAmount:          req.QuotedAmount,
		QuotedCurrency:        req.QuotedCurrency,
		ReservationTTLSeconds: req.ReservationTTLSeconds,
		AssignedSmithID:       req.AssignedSmithID,
	})
	if err != nil {
		s.writeDomainError(w, r, err)
		return
	}
	writeJSON(w, stdhttp.StatusOK, toCommissionDTO(c))
}

func (s *Server) handleAssignSmith(w stdhttp.ResponseWriter, r *stdhttp.Request) {
	actor, _ := app.ActorFromContext(r.Context())
	id, err := uuid.Parse(r.PathValue("commission_id"))
	if err != nil {
		s.writeDomainError(w, r, fmt.Errorf("%w: invalid commission_id", domain.ErrValidation))
		return
	}
	var req assignSmithRequest
	if err := decodeRequiredJSON(r, &req); err != nil {
		s.writeDomainError(w, r, fmt.Errorf("%w: %v", domain.ErrValidation, err))
		return
	}
	c, err := s.useCases.AssignSmith(r.Context(), actor, id, req.AssignedSmithID)
	if err != nil {
		s.writeDomainError(w, r, err)
		return
	}
	writeJSON(w, stdhttp.StatusOK, toCommissionDTO(c))
}

func (s *Server) handleStartCommission(w stdhttp.ResponseWriter, r *stdhttp.Request) {
	actor, _ := app.ActorFromContext(r.Context())
	id, err := uuid.Parse(r.PathValue("commission_id"))
	if err != nil {
		s.writeDomainError(w, r, fmt.Errorf("%w: invalid commission_id", domain.ErrValidation))
		return
	}
	c, err := s.useCases.StartCommission(r.Context(), actor, id)
	if err != nil {
		s.writeDomainError(w, r, err)
		return
	}
	writeJSON(w, stdhttp.StatusOK, toCommissionDTO(c))
}

func (s *Server) handleCompleteCommission(w stdhttp.ResponseWriter, r *stdhttp.Request) {
	actor, _ := app.ActorFromContext(r.Context())
	id, err := uuid.Parse(r.PathValue("commission_id"))
	if err != nil {
		s.writeDomainError(w, r, fmt.Errorf("%w: invalid commission_id", domain.ErrValidation))
		return
	}
	var req completeCommissionRequest
	if err := decodeOptionalJSON(r, &req); err != nil {
		s.writeDomainError(w, r, fmt.Errorf("%w: %v", domain.ErrValidation, err))
		return
	}
	c, err := s.useCases.CompleteCommission(r.Context(), actor, id, req.CompletionNotes)
	if err != nil {
		s.writeDomainError(w, r, err)
		return
	}
	writeJSON(w, stdhttp.StatusOK, toCommissionDTO(c))
}

func (s *Server) handleCancelCommission(w stdhttp.ResponseWriter, r *stdhttp.Request) {
	actor, _ := app.ActorFromContext(r.Context())
	id, err := uuid.Parse(r.PathValue("commission_id"))
	if err != nil {
		s.writeDomainError(w, r, fmt.Errorf("%w: invalid commission_id", domain.ErrValidation))
		return
	}
	var req cancelCommissionRequest
	if err := decodeOptionalJSON(r, &req); err != nil {
		s.writeDomainError(w, r, fmt.Errorf("%w: %v", domain.ErrValidation, err))
		return
	}
	c, err := s.useCases.CancelCommission(r.Context(), actor, id, req.Reason)
	if err != nil {
		s.writeDomainError(w, r, err)
		return
	}
	writeJSON(w, stdhttp.StatusOK, toCommissionDTO(c))
}
