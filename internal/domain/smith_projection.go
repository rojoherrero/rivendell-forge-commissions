package domain

import (
	"time"

	"github.com/google/uuid"
)

// SmithProjection is the local CQRS read-model row hydrated from FORGE_SMITHS.
type SmithProjection struct {
	IdentityID   uuid.UUID
	DisplayName  string
	Rank         string
	Availability string
	Specialties  []ItemCategory
	Bio          string
	Active       bool
	UpdatedAt    time.Time
}

// SmithProjectionFilter constrains queries against local smith_projections.
type SmithProjectionFilter struct {
	Active       *bool
	Availability string
	Specialty    ItemCategory
	Rank         string
}

// CommissionFilter constrains paginated commission listing queries.
type CommissionFilter struct {
	Status          Status
	AssignedSmithID *uuid.UUID
	PatronID        *uuid.UUID
	ItemCategory    ItemCategory
	Priority        Priority
	Limit           int
	Offset          int
}
