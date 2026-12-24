package app

import (
	"context"
	"fmt"
	"strings"

	"github.com/google/uuid"
	"github.com/rojoherrero/rivendell-forge-commissions/internal/domain"
)

type ApproveCommissionInput struct {
	RequiredMaterials     *[]domain.MaterialRequirement
	QuotedAmount          *int64
	QuotedCurrency        string
	ReservationTTLSeconds int64
	AssignedSmithID       *uuid.UUID
}

func (s *CommissionService) ApproveCommission(ctx context.Context, actor Actor, id uuid.UUID, in ApproveCommissionInput) (domain.Commission, error) {
	if !actor.IsManager() {
		return domain.Commission{}, fmt.Errorf("%w: master_smith or steward role required", domain.ErrForbidden)
	}
	if in.ReservationTTLSeconds < 0 {
		return domain.Commission{}, fmt.Errorf("%w: reservation_ttl_seconds must be >= 0", domain.ErrValidation)
	}
	if in.QuotedAmount != nil && *in.QuotedAmount < 0 {
		return domain.Commission{}, fmt.Errorf("%w: quoted_amount must be >= 0", domain.ErrValidation)
	}

	var current domain.Commission
	var assignedSmith *domain.SmithProjection
	if err := s.uow.WithinTx(ctx, func(txCtx context.Context, repos TxRepositories) error {
		c, err := repos.Commissions.GetByID(txCtx, id)
		if err != nil {
			return err
		}
		if !c.CanApprove() {
			return fmt.Errorf("%w: commission in status %q cannot be approved", domain.ErrInvalidTransition, c.Status)
		}
		if in.AssignedSmithID != nil && *in.AssignedSmithID != uuid.Nil {
			sp, err := validateActiveSmith(txCtx, repos.Smiths, *in.AssignedSmithID)
			if err != nil {
				return err
			}
			assignedSmith = &sp
		}
		current = c
		return nil
	}); err != nil {
		return domain.Commission{}, err
	}

	materials := current.RequiredMaterials
	if in.RequiredMaterials != nil {
		norm, err := domain.NormalizeMaterialRequirements(*in.RequiredMaterials)
		if err != nil {
			return domain.Commission{}, err
		}
		materials = norm
	}

	var reserved *ReserveMaterialsResult
	nextAttempt := current.ReservationAttempt
	reservationKey := current.ReservationKey
	if len(materials) > 0 {
		attempt, key := current.NextReservationAttempt()
		nextAttempt = attempt
		reservationKey = key
		res, err := s.materials.ReserveMaterials(
			ctx,
			key,
			current.ID,
			materials,
			in.ReservationTTLSeconds,
			fmt.Sprintf("Reserve materials for commission %s", current.Title),
		)
		if err != nil {
			return domain.Commission{}, err
		}
		reserved = &res
	}

	now := s.clock.Now()
	var updated domain.Commission
	err := s.uow.WithinTx(ctx, func(txCtx context.Context, repos TxRepositories) error {
		c, err := repos.Commissions.GetByID(txCtx, id)
		if err != nil {
			return err
		}
		if !c.CanApprove() {
			return fmt.Errorf("%w: commission status changed concurrently to %q", domain.ErrConflict, c.Status)
		}

		c.RequiredMaterials = materials
		c.Status = domain.StatusApproved
		c.ApprovedBy = &actor.UserID
		c.ApprovedAt = &now
		c.UpdatedAt = now
		if assignedSmith != nil {
			sid := assignedSmith.IdentityID
			c.AssignedSmithID = &sid
			c.AssignedSmith = assignedSmith
		}
		if reserved != nil {
			rid := reserved.ReservationID
			c.ReservationID = &rid
			c.ReservationKey = reservationKey
			c.ReservationAttempt = nextAttempt
			c.ReservationStatus = domain.ReservationReserved
			c.ReservationExpiresAt = reserved.ExpiresAt
		} else {
			c.ReservationID = nil
			c.ReservationKey = ""
			c.ReservationStatus = domain.ReservationNone
			c.ReservationExpiresAt = nil
		}

		quotedCurrency := strings.TrimSpace(in.QuotedCurrency)
		if quotedCurrency == "" {
			quotedCurrency = domain.DefaultQuotedCurrency
		}
		if in.QuotedAmount != nil {
			amt := *in.QuotedAmount
			c.QuotedAmount = &amt
			c.QuotedCurrency = quotedCurrency
			c.QuotedAt = &now
		}

		if err := repos.Commissions.Update(txCtx, c); err != nil {
			return err
		}
		if err := repos.Outbox.Enqueue(txCtx, domain.CommissionApprovedEvent{
			Metadata:          s.newEventMeta(txCtx, domain.SubjectCommissionApproved, ""),
			CommissionID:      c.ID,
			PatronID:          c.PatronID,
			ApprovedBy:        actor.UserID,
			AssignedSmithID:   c.AssignedSmithID,
			ReservationID:     c.ReservationID,
			ReservationKey:    c.ReservationKey,
			RequiredMaterials: c.RequiredMaterials,
		}); err != nil {
			return err
		}
		if in.QuotedAmount != nil {
			if err := repos.Outbox.Enqueue(txCtx, domain.CommissionQuotedEvent{
				Metadata:       s.newEventMeta(txCtx, domain.SubjectCommissionQuoted, ""),
				CommissionID:   c.ID,
				PatronID:       c.PatronID,
				QuotedAmount:   *c.QuotedAmount,
				QuotedCurrency: c.QuotedCurrency,
				QuotedAt:       now,
			}); err != nil {
				return err
			}
		}
		if err := attachAssignedSmith(txCtx, repos.Smiths, &c); err != nil {
			return err
		}
		updated = c
		return nil
	})
	if err != nil {
		if reserved != nil && !reserved.AlreadyExisted {
			if relErr := s.materials.ReleaseReservation(ctx, reserved.ReservationID, "compensating release after db failure"); relErr != nil {
				s.logger.WarnContext(ctx, "compensating material reservation release failed", "reservation_id", reserved.ReservationID, "err", relErr)
			}
		}
		return domain.Commission{}, err
	}
	return updated, nil
}
