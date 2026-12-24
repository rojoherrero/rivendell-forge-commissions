package http

import (
	"time"

	"github.com/google/uuid"
	"github.com/rojoherrero/rivendell-forge-commissions/internal/app"
	"github.com/rojoherrero/rivendell-forge-commissions/internal/domain"
)

type healthResponse struct {
	Status string `json:"status"`
}

type errorResponse struct {
	Code      string `json:"code"`
	Message   string `json:"message"`
	RequestID string `json:"request_id,omitempty"`
}

type materialRequirementDTO struct {
	MaterialID uuid.UUID `json:"material_id"`
	Quantity   int64     `json:"quantity"`
}

type projectedSmithDTO struct {
	IdentityID   uuid.UUID             `json:"identity_id"`
	DisplayName  string                `json:"display_name"`
	Rank         string                `json:"rank"`
	Availability string                `json:"availability"`
	Specialties  []domain.ItemCategory `json:"specialties"`
	Bio          string                `json:"bio"`
	Active       bool                  `json:"active"`
	UpdatedAt    time.Time             `json:"updated_at"`
}

type projectedSmithListResponse struct {
	Items []projectedSmithDTO `json:"items"`
	Total int                 `json:"total"`
}

type commissionDTO struct {
	ID                   uuid.UUID                `json:"id"`
	PatronID             uuid.UUID                `json:"patron_id"`
	Title                string                   `json:"title"`
	Description          string                   `json:"description"`
	ItemCategory         domain.ItemCategory      `json:"item_category"`
	Priority             domain.Priority          `json:"priority"`
	Status               domain.Status            `json:"status"`
	RequiredMaterials    []materialRequirementDTO `json:"required_materials"`
	AssignedSmithID      *uuid.UUID               `json:"assigned_smith_id"`
	AssignedSmithActive  *bool                    `json:"assigned_smith_active"`
	AssignedSmith        *projectedSmithDTO       `json:"assigned_smith"`
	ReservationID        *uuid.UUID               `json:"reservation_id"`
	ReservationKey       string                   `json:"reservation_key"`
	ReservationAttempt   int                      `json:"reservation_attempt"`
	ReservationStatus    domain.ReservationStatus `json:"reservation_status"`
	ReservationExpiresAt *time.Time               `json:"reservation_expires_at"`
	QuotedAmount         *int64                   `json:"quoted_amount"`
	QuotedCurrency       string                   `json:"quoted_currency"`
	QuotedAt             *time.Time               `json:"quoted_at"`
	ApprovedBy           *uuid.UUID               `json:"approved_by"`
	ApprovedAt           *time.Time               `json:"approved_at"`
	StartedAt            *time.Time               `json:"started_at"`
	CompletedAt          *time.Time               `json:"completed_at"`
	CancelledAt          *time.Time               `json:"cancelled_at"`
	CancellationReason   string                   `json:"cancellation_reason"`
	CompletionNotes      string                   `json:"completion_notes"`
	CreatedBy            uuid.UUID                `json:"created_by"`
	CreatedAt            time.Time                `json:"created_at"`
	UpdatedAt            time.Time                `json:"updated_at"`
}

type commissionListResponse struct {
	Items  []commissionDTO `json:"items"`
	Total  int             `json:"total"`
	Limit  int             `json:"limit"`
	Offset int             `json:"offset"`
}

type submitCommissionRequest struct {
	PatronID          *uuid.UUID               `json:"patron_id"`
	Title             string                   `json:"title"`
	Description       string                   `json:"description"`
	ItemCategory      domain.ItemCategory      `json:"item_category"`
	Priority          domain.Priority          `json:"priority"`
	RequiredMaterials []materialRequirementDTO `json:"required_materials"`
}

type checkMaterialsRequest struct {
	RequiredMaterials *[]materialRequirementDTO `json:"required_materials"`
}

type materialAvailabilityItemDTO struct {
	MaterialID        uuid.UUID `json:"material_id"`
	RequestedQuantity int64     `json:"requested_quantity"`
	AvailableQuantity int64     `json:"available_quantity"`
	Sufficient        bool      `json:"sufficient"`
	Found             bool      `json:"found"`
}

type checkMaterialsResponse struct {
	AllSufficient bool                          `json:"all_sufficient"`
	Items         []materialAvailabilityItemDTO `json:"items"`
}

type approveCommissionRequest struct {
	RequiredMaterials     *[]materialRequirementDTO `json:"required_materials"`
	QuotedAmount          *int64                    `json:"quoted_amount"`
	QuotedCurrency        string                    `json:"quoted_currency"`
	ReservationTTLSeconds int64                     `json:"reservation_ttl_seconds"`
	AssignedSmithID       *uuid.UUID                `json:"assigned_smith_id"`
}

type assignSmithRequest struct {
	AssignedSmithID uuid.UUID `json:"assigned_smith_id"`
}

type completeCommissionRequest struct {
	CompletionNotes string `json:"completion_notes"`
}

type cancelCommissionRequest struct {
	Reason string `json:"reason"`
}

func toProjectedSmithDTO(p domain.SmithProjection) projectedSmithDTO {
	specs := p.Specialties
	if specs == nil {
		specs = []domain.ItemCategory{}
	}
	return projectedSmithDTO{
		IdentityID:   p.IdentityID,
		DisplayName:  p.DisplayName,
		Rank:         p.Rank,
		Availability: p.Availability,
		Specialties:  specs,
		Bio:          p.Bio,
		Active:       p.Active,
		UpdatedAt:    p.UpdatedAt,
	}
}

func toCommissionDTO(c domain.Commission) commissionDTO {
	mats := make([]materialRequirementDTO, 0, len(c.RequiredMaterials))
	for _, m := range c.RequiredMaterials {
		mats = append(mats, materialRequirementDTO{MaterialID: m.MaterialID, Quantity: m.Quantity})
	}
	var smithDTO *projectedSmithDTO
	var smithActive *bool
	if c.AssignedSmith != nil {
		d := toProjectedSmithDTO(*c.AssignedSmith)
		smithDTO = &d
		active := c.AssignedSmith.Active
		smithActive = &active
	}
	return commissionDTO{
		ID:                   c.ID,
		PatronID:             c.PatronID,
		Title:                c.Title,
		Description:          c.Description,
		ItemCategory:         c.ItemCategory,
		Priority:             c.Priority,
		Status:               c.Status,
		RequiredMaterials:    mats,
		AssignedSmithID:      c.AssignedSmithID,
		AssignedSmithActive:  smithActive,
		AssignedSmith:        smithDTO,
		ReservationID:        c.ReservationID,
		ReservationKey:       c.ReservationKey,
		ReservationAttempt:   c.ReservationAttempt,
		ReservationStatus:    c.ReservationStatus,
		ReservationExpiresAt: c.ReservationExpiresAt,
		QuotedAmount:         c.QuotedAmount,
		QuotedCurrency:       c.QuotedCurrency,
		QuotedAt:             c.QuotedAt,
		ApprovedBy:           c.ApprovedBy,
		ApprovedAt:           c.ApprovedAt,
		StartedAt:            c.StartedAt,
		CompletedAt:          c.CompletedAt,
		CancelledAt:          c.CancelledAt,
		CancellationReason:   c.CancellationReason,
		CompletionNotes:      c.CompletionNotes,
		CreatedBy:            c.CreatedBy,
		CreatedAt:            c.CreatedAt,
		UpdatedAt:            c.UpdatedAt,
	}
}

func fromMaterialDTOs(in []materialRequirementDTO) []domain.MaterialRequirement {
	out := make([]domain.MaterialRequirement, 0, len(in))
	for _, m := range in {
		out = append(out, domain.MaterialRequirement{MaterialID: m.MaterialID, Quantity: m.Quantity})
	}
	return out
}

func toCheckMaterialsResponse(res app.MaterialsAvailabilityResult) checkMaterialsResponse {
	items := make([]materialAvailabilityItemDTO, 0, len(res.Items))
	for _, it := range res.Items {
		items = append(items, materialAvailabilityItemDTO{
			MaterialID:        it.MaterialID,
			RequestedQuantity: it.RequestedQuantity,
			AvailableQuantity: it.AvailableQuantity,
			Sufficient:        it.Sufficient,
			Found:             it.Found,
		})
	}
	return checkMaterialsResponse{
		AllSufficient: res.AllSufficient,
		Items:         items,
	}
}
