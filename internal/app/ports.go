package app

import (
	"context"
	"time"

	"github.com/google/uuid"
	"github.com/rojoherrero/rivendell-forge-commissions/internal/domain"
)

// Actor identifies the authenticated caller extracted from a verified Ed25519 JWT.
type Actor struct {
	UserID uuid.UUID
	Email  string
	Roles  []domain.Role
}

func (a Actor) IsStaff() bool {
	return domain.HasAnyRole(a.Roles, domain.RoleSteward, domain.RoleMasterSmith, domain.RoleSmith)
}

func (a Actor) IsManager() bool {
	return domain.HasAnyRole(a.Roles, domain.RoleSteward, domain.RoleMasterSmith)
}

// TokenVerifier validates a Bearer access token into an Actor.
type TokenVerifier interface {
	VerifyAccessToken(ctx context.Context, rawToken string) (Actor, error)
}

// Clock provides current UTC time (injectable for deterministic unit tests).
type Clock interface {
	Now() time.Time
}

type SystemClock struct{}

func (SystemClock) Now() time.Time { return time.Now().UTC() }

// CommissionRepository persists Commission aggregates and their material requirements.
type CommissionRepository interface {
	Create(ctx context.Context, c domain.Commission) error
	GetByID(ctx context.Context, id uuid.UUID) (domain.Commission, error)
	GetByIDForUpdate(ctx context.Context, id uuid.UUID) (domain.Commission, error)
	GetByReservationID(ctx context.Context, reservationID uuid.UUID) (domain.Commission, error)
	GetByReservationIDForUpdate(ctx context.Context, reservationID uuid.UUID) (domain.Commission, error)
	List(ctx context.Context, filter domain.CommissionFilter) ([]domain.Commission, int, error)
	Update(ctx context.Context, c domain.Commission) error
}

// SmithProjectionRepository persists the local FORGE_SMITHS read model.
type SmithProjectionRepository interface {
	UpsertOnboarded(ctx context.Context, p domain.SmithProjection) error
	UpdateProfile(ctx context.Context, p domain.SmithProjection) error
	UpdateAvailability(ctx context.Context, identityID uuid.UUID, availability string, updatedAt time.Time) error
	MarkDeactivated(ctx context.Context, identityID uuid.UUID, updatedAt time.Time) error
	GetByID(ctx context.Context, identityID uuid.UUID) (domain.SmithProjection, error)
	GetByIDs(ctx context.Context, ids []uuid.UUID) (map[uuid.UUID]domain.SmithProjection, error)
	List(ctx context.Context, filter domain.SmithProjectionFilter) ([]domain.SmithProjection, error)
}

// ProcessedEventsRepository deduplicates inbound NATS JetStream deliveries.
type ProcessedEventsRepository interface {
	MarkProcessed(ctx context.Context, eventID uuid.UUID, subject string) (inserted bool, err error)
}

// OutboxWriter enqueues serialized domain events inside the active transaction.
type OutboxWriter interface {
	Enqueue(ctx context.Context, event domain.DomainEvent) error
}

// TxRepositories bundles transaction-scoped repositories exposed by UnitOfWork.
type TxRepositories struct {
	Commissions     CommissionRepository
	Smiths          SmithProjectionRepository
	ProcessedEvents ProcessedEventsRepository
	Outbox          OutboxWriter
}

// UnitOfWork executes fn inside an atomic database transaction.
type UnitOfWork interface {
	WithinTx(ctx context.Context, fn func(ctx context.Context, repos TxRepositories) error) error
}

// MaterialsAvailabilityItem represents one material stock check result from materials gRPC.
type MaterialsAvailabilityItem struct {
	MaterialID        uuid.UUID
	RequestedQuantity int64
	AvailableQuantity int64
	Sufficient        bool
	Found             bool
}

// MaterialsAvailabilityResult is returned by MaterialsClient.CheckAvailability.
type MaterialsAvailabilityResult struct {
	AllSufficient bool
	Items         []MaterialsAvailabilityItem
}

// ReserveMaterialsResult is returned by MaterialsClient.ReserveMaterials.
type ReserveMaterialsResult struct {
	ReservationID  uuid.UUID
	ReservationKey string
	Status         domain.ReservationStatus
	ExpiresAt      *time.Time
	AlreadyExisted bool
}

// MaterialsClient is the narrow synchronous port over internal materials gRPC (:9093).
type MaterialsClient interface {
	CheckAvailability(ctx context.Context, items []domain.MaterialRequirement) (MaterialsAvailabilityResult, error)
	ReserveMaterials(
		ctx context.Context,
		reservationKey string,
		commissionID uuid.UUID,
		items []domain.MaterialRequirement,
		ttlSeconds int64,
		reason string,
	) (ReserveMaterialsResult, error)
	ConsumeReservation(ctx context.Context, reservationID uuid.UUID, reason string) error
	ReleaseReservation(ctx context.Context, reservationID uuid.UUID, reason string) error
}
