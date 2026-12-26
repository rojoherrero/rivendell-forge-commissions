package domain

import (
	"time"

	"github.com/google/uuid"
)

const (
	SubjectCommissionSubmitted        = "forge.commissions.v1.submitted"
	SubjectCommissionQuoted           = "forge.commissions.v1.quoted"
	SubjectCommissionApproved         = "forge.commissions.v1.approved"
	SubjectCommissionAssigned         = "forge.commissions.v1.assigned"
	SubjectCommissionStarted          = "forge.commissions.v1.started"
	SubjectCommissionCompleted        = "forge.commissions.v1.completed"
	SubjectCommissionCancelled        = "forge.commissions.v1.cancelled"
	SubjectCommissionMaterialsExpired = "forge.commissions.v1.materials_expired"
)

// DomainEvent is a sealed marker interface implemented by all outbound commission events.
type DomainEvent interface {
	isDomainEvent()
}

// EventMetadata is transport-agnostic metadata carried on emitted domain events.
type EventMetadata struct {
	EventID       uuid.UUID
	EventType     string
	OccurredAt    time.Time
	Producer      string
	CorrelationID string
	CausationID   string
}

type CommissionSubmittedEvent struct {
	Metadata          EventMetadata
	CommissionID      uuid.UUID
	PatronID          uuid.UUID
	Title             string
	ItemCategory      ItemCategory
	Priority          Priority
	RequiredMaterials []MaterialRequirement
}

type CommissionQuotedEvent struct {
	Metadata       EventMetadata
	CommissionID   uuid.UUID
	PatronID       uuid.UUID
	QuotedAmount   int64
	QuotedCurrency string
	QuotedAt       time.Time
}

type CommissionApprovedEvent struct {
	Metadata          EventMetadata
	CommissionID      uuid.UUID
	PatronID          uuid.UUID
	ApprovedBy        uuid.UUID
	AssignedSmithID   *uuid.UUID
	ReservationID     *uuid.UUID
	ReservationKey    string
	RequiredMaterials []MaterialRequirement
}

type CommissionAssignedEvent struct {
	Metadata        EventMetadata
	CommissionID    uuid.UUID
	AssignedSmithID uuid.UUID
	PreviousSmithID *uuid.UUID
}

type CommissionStartedEvent struct {
	Metadata        EventMetadata
	CommissionID    uuid.UUID
	AssignedSmithID uuid.UUID
	ReservationID   *uuid.UUID
}

type CommissionCompletedEvent struct {
	Metadata        EventMetadata
	CommissionID    uuid.UUID
	PatronID        uuid.UUID
	AssignedSmithID uuid.UUID
	CompletionNotes string
}

type CommissionCancelledEvent struct {
	Metadata       EventMetadata
	CommissionID   uuid.UUID
	PatronID       uuid.UUID
	PreviousStatus Status
	ReservationID  *uuid.UUID
	Reason         string
}

type CommissionMaterialsExpiredEvent struct {
	Metadata       EventMetadata
	CommissionID   uuid.UUID
	ReservationID  uuid.UUID
	ReservationKey string
	Reason         string
}

func (CommissionSubmittedEvent) isDomainEvent()        {}
func (CommissionQuotedEvent) isDomainEvent()           {}
func (CommissionApprovedEvent) isDomainEvent()         {}
func (CommissionAssignedEvent) isDomainEvent()         {}
func (CommissionStartedEvent) isDomainEvent()          {}
func (CommissionCompletedEvent) isDomainEvent()        {}
func (CommissionCancelledEvent) isDomainEvent()        {}
func (CommissionMaterialsExpiredEvent) isDomainEvent() {}

// Inbound event models decoded from FORGE_SMITHS and FORGE_MATERIALS.

type SmithOnboardedEvent struct {
	EventID      uuid.UUID
	OccurredAt   time.Time
	IdentityID   uuid.UUID
	DisplayName  string
	Rank         string
	Availability string
}

type SmithProfileUpdatedEvent struct {
	EventID     uuid.UUID
	OccurredAt  time.Time
	IdentityID  uuid.UUID
	DisplayName string
	Rank        string
	Specialties []ItemCategory
	Bio         string
}

type SmithAvailabilityChangedEvent struct {
	EventID             uuid.UUID
	OccurredAt          time.Time
	IdentityID          uuid.UUID
	CurrentAvailability string
}

type SmithDeactivatedEvent struct {
	EventID    uuid.UUID
	OccurredAt time.Time
	IdentityID uuid.UUID
	Reason     string
}

type MaterialsReleasedEvent struct {
	EventID       uuid.UUID
	CorrelationID string
	OccurredAt    time.Time
	ReservationID uuid.UUID
	CommissionID  uuid.UUID
	Reason        string
	Expired       bool
}
