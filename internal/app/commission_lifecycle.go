package app

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/rojoherrero/rivendell-forge-commissions/internal/domain"
)

func (s *CommissionService) AssignSmith(ctx context.Context, actor Actor, id, smithID uuid.UUID) (domain.Commission, error) {
	if !actor.IsManager() {
		return domain.Commission{}, fmt.Errorf("%w: master_smith or steward role required", domain.ErrForbidden)
	}
	if smithID == uuid.Nil {
		return domain.Commission{}, fmt.Errorf("%w: assigned_smith_id is required", domain.ErrValidation)
	}

	now := s.clock.Now()
	var updated domain.Commission
	err := s.uow.WithinTx(ctx, func(txCtx context.Context, repos TxRepositories) error {
		c, err := repos.Commissions.GetByIDForUpdate(txCtx, id)
		if err != nil {
			return err
		}
		if !c.CanAssign() {
			return fmt.Errorf("%w: cannot assign smith when commission is %q", domain.ErrInvalidTransition, c.Status)
		}
		sp, err := validateActiveSmith(txCtx, repos.Smiths, smithID)
		if err != nil {
			return err
		}

		prev := c.AssignedSmithID
		c.AssignedSmithID = &smithID
		c.AssignedSmith = &sp
		c.UpdatedAt = now
		if err := repos.Commissions.Update(txCtx, c); err != nil {
			return err
		}
		if err := repos.Outbox.Enqueue(txCtx, domain.CommissionAssignedEvent{
			Metadata:        s.newEventMeta(txCtx, domain.SubjectCommissionAssigned, ""),
			CommissionID:    c.ID,
			AssignedSmithID: smithID,
			PreviousSmithID: prev,
		}); err != nil {
			return err
		}
		updated = c
		return nil
	})
	return updated, err
}

func (s *CommissionService) StartCommission(ctx context.Context, actor Actor, id uuid.UUID) (domain.Commission, error) {
	current, err := s.commissions.GetByID(ctx, id)
	if err != nil {
		return domain.Commission{}, err
	}
	if !canWorkCommission(actor, current) {
		return domain.Commission{}, fmt.Errorf("%w: only the assigned smith, master_smith, or steward can start forging", domain.ErrForbidden)
	}
	if !current.CanStart() {
		return domain.Commission{}, fmt.Errorf("%w: commission in status %q cannot be started", domain.ErrInvalidTransition, current.Status)
	}
	if current.AssignedSmithID == nil {
		return domain.Commission{}, fmt.Errorf("%w: commission must have an assigned smith before starting", domain.ErrConflict)
	}
	if _, err := validateActiveSmith(ctx, s.smiths, *current.AssignedSmithID); err != nil {
		return domain.Commission{}, err
	}

	var consumedReservationID *uuid.UUID
	if current.ReservationStatus == domain.ReservationReserved && current.ReservationID != nil {
		if err := s.materials.ConsumeReservation(ctx, *current.ReservationID, fmt.Sprintf("Start forging commission %s", current.Title)); err != nil {
			return domain.Commission{}, err
		}
		rid := *current.ReservationID
		consumedReservationID = &rid
	}

	now := s.clock.Now()
	var updated domain.Commission
	err = s.uow.WithinTx(ctx, func(txCtx context.Context, repos TxRepositories) error {
		c, err := repos.Commissions.GetByIDForUpdate(txCtx, id)
		if err != nil {
			return err
		}
		if !c.CanStart() {
			return fmt.Errorf("%w: commission status changed concurrently to %q", domain.ErrConflict, c.Status)
		}
		if c.AssignedSmithID == nil {
			return fmt.Errorf("%w: commission must have an assigned smith before starting", domain.ErrConflict)
		}
		c.Status = domain.StatusInProgress
		c.StartedAt = &now
		c.UpdatedAt = now
		if c.ReservationStatus == domain.ReservationReserved {
			c.ReservationStatus = domain.ReservationConsumed
		}
		if err := repos.Commissions.Update(txCtx, c); err != nil {
			return err
		}
		if err := repos.Outbox.Enqueue(txCtx, domain.CommissionStartedEvent{
			Metadata:        s.newEventMeta(txCtx, domain.SubjectCommissionStarted, ""),
			CommissionID:    c.ID,
			AssignedSmithID: *c.AssignedSmithID,
			ReservationID:   c.ReservationID,
		}); err != nil {
			return err
		}
		if err := attachAssignedSmith(txCtx, repos.Smiths, &c); err != nil {
			return err
		}
		updated = c
		return nil
	})
	if err != nil && consumedReservationID != nil {
		s.logger.ErrorContext(ctx, "db commit failed after material reservation consumption; manual reconciliation required",
			"commission_id", id,
			"reservation_id", *consumedReservationID,
			"err", err,
		)
	}
	return updated, err
}

func (s *CommissionService) CompleteCommission(ctx context.Context, actor Actor, id uuid.UUID, notes string) (domain.Commission, error) {
	notes = strings.TrimSpace(notes)
	if utf8.RuneCountInString(notes) > 2000 {
		return domain.Commission{}, fmt.Errorf("%w: completion_notes exceeds 2000 characters", domain.ErrValidation)
	}

	now := s.clock.Now()
	var updated domain.Commission
	err := s.uow.WithinTx(ctx, func(txCtx context.Context, repos TxRepositories) error {
		c, err := repos.Commissions.GetByIDForUpdate(txCtx, id)
		if err != nil {
			return err
		}
		if !canWorkCommission(actor, c) {
			return fmt.Errorf("%w: only the assigned smith, master_smith, or steward can complete forging", domain.ErrForbidden)
		}
		if !c.CanComplete() {
			return fmt.Errorf("%w: commission in status %q cannot be completed", domain.ErrInvalidTransition, c.Status)
		}
		c.Status = domain.StatusCompleted
		c.CompletionNotes = notes
		c.CompletedAt = &now
		c.UpdatedAt = now
		if err := repos.Commissions.Update(txCtx, c); err != nil {
			return err
		}
		var smithID uuid.UUID
		if c.AssignedSmithID != nil {
			smithID = *c.AssignedSmithID
		}
		if err := repos.Outbox.Enqueue(txCtx, domain.CommissionCompletedEvent{
			Metadata:        s.newEventMeta(txCtx, domain.SubjectCommissionCompleted, ""),
			CommissionID:    c.ID,
			PatronID:        c.PatronID,
			AssignedSmithID: smithID,
			CompletionNotes: c.CompletionNotes,
		}); err != nil {
			return err
		}
		if err := attachAssignedSmith(txCtx, repos.Smiths, &c); err != nil {
			return err
		}
		updated = c
		return nil
	})
	return updated, err
}

func (s *CommissionService) CancelCommission(ctx context.Context, actor Actor, id uuid.UUID, reason string) (domain.Commission, error) {
	reason = strings.TrimSpace(reason)
	if utf8.RuneCountInString(reason) > 500 {
		return domain.Commission{}, fmt.Errorf("%w: reason exceeds 500 characters", domain.ErrValidation)
	}

	current, err := s.commissions.GetByID(ctx, id)
	if err != nil {
		return domain.Commission{}, err
	}
	if !current.CanCancel() {
		return domain.Commission{}, fmt.Errorf("%w: commission in terminal status %q cannot be cancelled", domain.ErrInvalidTransition, current.Status)
	}
	if !actor.IsManager() {
		if current.PatronID != actor.UserID || current.Status != domain.StatusSubmitted {
			return domain.Commission{}, fmt.Errorf("%w: patrons may only cancel their own submitted commissions", domain.ErrForbidden)
		}
	}

	var releasedReservationID *uuid.UUID
	if current.ReservationStatus == domain.ReservationReserved && current.ReservationID != nil {
		releaseReason := reason
		if releaseReason == "" {
			releaseReason = "Commission cancelled"
		}
		if err := s.materials.ReleaseReservation(ctx, *current.ReservationID, releaseReason); err != nil {
			return domain.Commission{}, err
		}
		rid := *current.ReservationID
		releasedReservationID = &rid
	}

	now := s.clock.Now()
	var updated domain.Commission
	err = s.uow.WithinTx(ctx, func(txCtx context.Context, repos TxRepositories) error {
		c, err := repos.Commissions.GetByIDForUpdate(txCtx, id)
		if err != nil {
			return err
		}
		if !c.CanCancel() {
			return fmt.Errorf("%w: commission status changed concurrently to %q", domain.ErrConflict, c.Status)
		}
		if !actor.IsManager() && (c.PatronID != actor.UserID || c.Status != domain.StatusSubmitted) {
			return fmt.Errorf("%w: patrons may only cancel their own submitted commissions", domain.ErrForbidden)
		}
		prevStatus := c.Status
		c.Status = domain.StatusCancelled
		c.CancellationReason = reason
		c.CancelledAt = &now
		c.UpdatedAt = now
		if c.ReservationStatus == domain.ReservationReserved {
			c.ReservationStatus = domain.ReservationReleased
		}
		if err := repos.Commissions.Update(txCtx, c); err != nil {
			return err
		}
		if err := repos.Outbox.Enqueue(txCtx, domain.CommissionCancelledEvent{
			Metadata:       s.newEventMeta(txCtx, domain.SubjectCommissionCancelled, ""),
			CommissionID:   c.ID,
			PatronID:       c.PatronID,
			PreviousStatus: prevStatus,
			ReservationID:  c.ReservationID,
			Reason:         c.CancellationReason,
		}); err != nil {
			return err
		}
		if err := attachAssignedSmith(txCtx, repos.Smiths, &c); err != nil {
			return err
		}
		updated = c
		return nil
	})
	if err != nil && releasedReservationID != nil {
		s.logger.ErrorContext(ctx, "db commit failed after material reservation release; manual reconciliation required",
			"commission_id", id,
			"reservation_id", *releasedReservationID,
			"err", err,
		)
	}
	return updated, err
}

func validateActiveSmith(ctx context.Context, smiths SmithProjectionRepository, smithID uuid.UUID) (domain.SmithProjection, error) {
	sp, err := smiths.GetByID(ctx, smithID)
	if err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			return domain.SmithProjection{}, fmt.Errorf("%w: smith %s not found in projection", domain.ErrConflict, smithID)
		}
		return domain.SmithProjection{}, err
	}
	if !sp.Active {
		return domain.SmithProjection{}, fmt.Errorf("%w: assigned smith %s is deactivated; reassign before continuing", domain.ErrConflict, smithID)
	}
	return sp, nil
}

func canWorkCommission(actor Actor, c domain.Commission) bool {
	if actor.IsManager() {
		return true
	}
	return domain.HasAnyRole(actor.Roles, domain.RoleSmith) && c.AssignedSmithID != nil && *c.AssignedSmithID == actor.UserID
}
