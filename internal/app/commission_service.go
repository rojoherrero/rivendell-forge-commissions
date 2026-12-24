package app

import (
	"context"
	"errors"
	"fmt"
	"log/slog"

	"github.com/google/uuid"
	"github.com/rojoherrero/rivendell-forge-commissions/internal/domain"
)

const producerName = "rivendell-forge-commissions"

// CommissionService orchestrates commission queries, intake, and lifecycle transitions.
type CommissionService struct {
	uow       UnitOfWork
	materials MaterialsClient
	clock     Clock
	logger    *slog.Logger
}

func NewCommissionService(uow UnitOfWork, materials MaterialsClient, clock Clock, logger *slog.Logger) *CommissionService {
	if clock == nil {
		clock = SystemClock{}
	}
	if logger == nil {
		logger = slog.Default()
	}
	return &CommissionService{
		uow:       uow,
		materials: materials,
		clock:     clock,
		logger:    logger,
	}
}

type SubmitCommissionInput struct {
	PatronID          *uuid.UUID
	Title             string
	Description       string
	ItemCategory      domain.ItemCategory
	Priority          domain.Priority
	RequiredMaterials []domain.MaterialRequirement
}

func (s *CommissionService) SubmitCommission(ctx context.Context, actor Actor, in SubmitCommissionInput) (domain.Commission, error) {
	if !domain.HasAnyRole(actor.Roles, domain.RolePatron, domain.RoleMasterSmith, domain.RoleSteward) {
		return domain.Commission{}, fmt.Errorf("%w: role cannot submit commissions", domain.ErrForbidden)
	}

	patronID := actor.UserID
	if actor.IsManager() && in.PatronID != nil && *in.PatronID != uuid.Nil {
		patronID = *in.PatronID
	}

	now := s.clock.Now()
	c, err := domain.NewCommission(
		uuid.New(),
		patronID,
		actor.UserID,
		in.Title,
		in.Description,
		in.ItemCategory,
		in.Priority,
		in.RequiredMaterials,
		now,
	)
	if err != nil {
		return domain.Commission{}, err
	}

	err = s.uow.WithinTx(ctx, func(txCtx context.Context, repos TxRepositories) error {
		if err := repos.Commissions.Create(txCtx, c); err != nil {
			return err
		}
		return repos.Outbox.Enqueue(txCtx, domain.CommissionSubmittedEvent{
			Metadata:          s.newEventMeta(txCtx, domain.SubjectCommissionSubmitted, ""),
			CommissionID:      c.ID,
			PatronID:          c.PatronID,
			Title:             c.Title,
			ItemCategory:      c.ItemCategory,
			Priority:          c.Priority,
			RequiredMaterials: c.RequiredMaterials,
		})
	})
	if err != nil {
		return domain.Commission{}, err
	}
	return c, nil
}

func (s *CommissionService) GetCommission(ctx context.Context, actor Actor, id uuid.UUID) (domain.Commission, error) {
	var out domain.Commission
	err := s.uow.WithinTx(ctx, func(txCtx context.Context, repos TxRepositories) error {
		c, err := repos.Commissions.GetByID(txCtx, id)
		if err != nil {
			return err
		}
		if !actor.IsStaff() && c.PatronID != actor.UserID {
			return fmt.Errorf("%w: patrons can only view their own commissions", domain.ErrForbidden)
		}
		if err := attachAssignedSmith(txCtx, repos.Smiths, &c); err != nil {
			return err
		}
		out = c
		return nil
	})
	return out, err
}

func (s *CommissionService) ListCommissions(ctx context.Context, actor Actor, filter domain.CommissionFilter) ([]domain.Commission, int, error) {
	if !actor.IsStaff() {
		uid := actor.UserID
		filter.PatronID = &uid
	}
	if filter.Limit <= 0 || filter.Limit > 100 {
		filter.Limit = 50
	}
	if filter.Offset < 0 {
		filter.Offset = 0
	}

	var items []domain.Commission
	var total int
	err := s.uow.WithinTx(ctx, func(txCtx context.Context, repos TxRepositories) error {
		list, count, err := repos.Commissions.List(txCtx, filter)
		if err != nil {
			return err
		}
		for i := range list {
			if err := attachAssignedSmith(txCtx, repos.Smiths, &list[i]); err != nil {
				return err
			}
		}
		items = list
		total = count
		return nil
	})
	return items, total, err
}

func (s *CommissionService) ListProjectedSmiths(ctx context.Context, actor Actor, filter domain.SmithProjectionFilter) ([]domain.SmithProjection, error) {
	if !actor.IsStaff() {
		return nil, fmt.Errorf("%w: staff role required", domain.ErrForbidden)
	}
	var items []domain.SmithProjection
	err := s.uow.WithinTx(ctx, func(txCtx context.Context, repos TxRepositories) error {
		list, err := repos.Smiths.List(txCtx, filter)
		if err != nil {
			return err
		}
		items = list
		return nil
	})
	return items, err
}

func (s *CommissionService) CheckCommissionMaterials(
	ctx context.Context,
	actor Actor,
	id uuid.UUID,
	overrideMaterials []domain.MaterialRequirement,
) (MaterialsAvailabilityResult, error) {
	if !actor.IsStaff() {
		return MaterialsAvailabilityResult{}, fmt.Errorf("%w: staff role required", domain.ErrForbidden)
	}

	var target []domain.MaterialRequirement
	if overrideMaterials != nil {
		norm, err := domain.NormalizeMaterialRequirements(overrideMaterials)
		if err != nil {
			return MaterialsAvailabilityResult{}, err
		}
		target = norm
	}

	err := s.uow.WithinTx(ctx, func(txCtx context.Context, repos TxRepositories) error {
		c, err := repos.Commissions.GetByID(txCtx, id)
		if err != nil {
			return err
		}
		if overrideMaterials == nil {
			target = c.RequiredMaterials
		}
		return nil
	})
	if err != nil {
		return MaterialsAvailabilityResult{}, err
	}
	if len(target) == 0 {
		return MaterialsAvailabilityResult{AllSufficient: true, Items: []MaterialsAvailabilityItem{}}, nil
	}
	return s.materials.CheckAvailability(ctx, target)
}

func (s *CommissionService) newEventMeta(ctx context.Context, eventType, causationID string) domain.EventMetadata {
	return domain.EventMetadata{
		EventID:       uuid.New(),
		EventType:     eventType,
		OccurredAt:    s.clock.Now(),
		Producer:      producerName,
		CorrelationID: CorrelationIDFromContext(ctx),
		CausationID:   causationID,
	}
}

func attachAssignedSmith(ctx context.Context, smiths SmithProjectionRepository, c *domain.Commission) error {
	if c.AssignedSmithID == nil {
		return nil
	}
	proj, err := smiths.GetByID(ctx, *c.AssignedSmithID)
	if err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			return nil
		}
		return err
	}
	c.AssignedSmith = &proj
	return nil
}
