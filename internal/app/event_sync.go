package app

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"
	"github.com/rojoherrero/rivendell-forge-commissions/internal/domain"
)

// EventSyncService projects FORGE_SMITHS events into local smith_projections and
// reconciles FORGE_MATERIALS reservation expirations idempotently.
type EventSyncService struct {
	uow   UnitOfWork
	clock Clock
}

func NewEventSyncService(uow UnitOfWork, clock Clock) *EventSyncService {
	if clock == nil {
		clock = SystemClock{}
	}
	return &EventSyncService{uow: uow, clock: clock}
}

func (s *EventSyncService) HandleSmithOnboarded(ctx context.Context, subject string, ev domain.SmithOnboardedEvent) error {
	return s.uow.WithinTx(ctx, func(txCtx context.Context, repos TxRepositories) error {
		inserted, err := repos.ProcessedEvents.MarkProcessed(txCtx, ev.EventID, subject)
		if err != nil || !inserted {
			return err
		}
		return repos.Smiths.UpsertOnboarded(txCtx, domain.SmithProjection{
			IdentityID:   ev.IdentityID,
			DisplayName:  ev.DisplayName,
			Rank:         ev.Rank,
			Availability: ev.Availability,
			Specialties:  []domain.ItemCategory{},
			Active:       true,
			UpdatedAt:    s.eventTime(ev.OccurredAt),
		})
	})
}

func (s *EventSyncService) HandleSmithProfileUpdated(ctx context.Context, subject string, ev domain.SmithProfileUpdatedEvent) error {
	return s.uow.WithinTx(ctx, func(txCtx context.Context, repos TxRepositories) error {
		inserted, err := repos.ProcessedEvents.MarkProcessed(txCtx, ev.EventID, subject)
		if err != nil || !inserted {
			return err
		}
		return repos.Smiths.UpdateProfile(txCtx, domain.SmithProjection{
			IdentityID:  ev.IdentityID,
			DisplayName: ev.DisplayName,
			Rank:        ev.Rank,
			Specialties: ev.Specialties,
			Bio:         ev.Bio,
			Active:      true,
			UpdatedAt:   s.eventTime(ev.OccurredAt),
		})
	})
}

func (s *EventSyncService) HandleSmithAvailabilityChanged(ctx context.Context, subject string, ev domain.SmithAvailabilityChangedEvent) error {
	return s.uow.WithinTx(ctx, func(txCtx context.Context, repos TxRepositories) error {
		inserted, err := repos.ProcessedEvents.MarkProcessed(txCtx, ev.EventID, subject)
		if err != nil || !inserted {
			return err
		}
		return repos.Smiths.UpdateAvailability(txCtx, ev.IdentityID, ev.CurrentAvailability, s.eventTime(ev.OccurredAt))
	})
}

func (s *EventSyncService) HandleSmithDeactivated(ctx context.Context, subject string, ev domain.SmithDeactivatedEvent) error {
	return s.uow.WithinTx(ctx, func(txCtx context.Context, repos TxRepositories) error {
		inserted, err := repos.ProcessedEvents.MarkProcessed(txCtx, ev.EventID, subject)
		if err != nil || !inserted {
			return err
		}
		return repos.Smiths.MarkDeactivated(txCtx, ev.IdentityID, s.eventTime(ev.OccurredAt))
	})
}

func (s *EventSyncService) HandleMaterialsReleased(ctx context.Context, subject string, ev domain.MaterialsReleasedEvent) error {
	return s.uow.WithinTx(ctx, func(txCtx context.Context, repos TxRepositories) error {
		inserted, err := repos.ProcessedEvents.MarkProcessed(txCtx, ev.EventID, subject)
		if err != nil || !inserted {
			return err
		}
		if !ev.Expired {
			return nil
		}

		c, err := repos.Commissions.GetByReservationIDForUpdate(txCtx, ev.ReservationID)
		if err != nil {
			if errors.Is(err, domain.ErrNotFound) {
				return nil
			}
			return err
		}
		if c.Status != domain.StatusApproved || c.ReservationStatus != domain.ReservationReserved {
			return nil
		}

		now := s.clock.Now()
		c.Status = domain.StatusMaterialsExpired
		c.ReservationStatus = domain.ReservationExpired
		c.UpdatedAt = now
		if err := repos.Commissions.Update(txCtx, c); err != nil {
			return err
		}
		return repos.Outbox.Enqueue(txCtx, domain.CommissionMaterialsExpiredEvent{
			Metadata: domain.EventMetadata{
				EventID:       uuid.New(),
				EventType:     domain.SubjectCommissionMaterialsExpired,
				OccurredAt:    now,
				Producer:      producerName,
				CorrelationID: ev.CorrelationID,
				CausationID:   ev.EventID.String(),
			},
			CommissionID:   c.ID,
			ReservationID:  ev.ReservationID,
			ReservationKey: c.ReservationKey,
			Reason:         ev.Reason,
		})
	})
}

func (s *EventSyncService) eventTime(occurredAt time.Time) time.Time {
	if occurredAt.IsZero() {
		return s.clock.Now()
	}
	return occurredAt.UTC()
}
