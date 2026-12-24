package domain

import "slices"

type Status string

const (
	StatusSubmitted        Status = "submitted"
	StatusApproved         Status = "approved"
	StatusMaterialsExpired Status = "materials_expired"
	StatusInProgress       Status = "in_progress"
	StatusCompleted        Status = "completed"
	StatusCancelled        Status = "cancelled"
)

func (s Status) Valid() bool {
	return slices.Contains([]Status{
		StatusSubmitted,
		StatusApproved,
		StatusMaterialsExpired,
		StatusInProgress,
		StatusCompleted,
		StatusCancelled,
	}, s)
}

func (s Status) IsTerminal() bool {
	return s == StatusCompleted || s == StatusCancelled
}

type ItemCategory string

const (
	CategoryBlades           ItemCategory = "blades"
	CategoryArmor            ItemCategory = "armor"
	CategoryMithrilWork      ItemCategory = "mithril_work"
	CategoryRunesmithing     ItemCategory = "runesmithing"
	CategoryJewelry          ItemCategory = "jewelry"
	CategoryArcheryFletching ItemCategory = "archery_fletching"
	CategoryRestoration      ItemCategory = "restoration"
)

func (c ItemCategory) Valid() bool {
	return slices.Contains([]ItemCategory{
		CategoryBlades,
		CategoryArmor,
		CategoryMithrilWork,
		CategoryRunesmithing,
		CategoryJewelry,
		CategoryArcheryFletching,
		CategoryRestoration,
	}, c)
}

type Priority string

const (
	PriorityStandard Priority = "standard"
	PriorityUrgent   Priority = "urgent"
	PriorityRoyal    Priority = "royal"
)

func (p Priority) Valid() bool {
	return slices.Contains([]Priority{PriorityStandard, PriorityUrgent, PriorityRoyal}, p)
}

type ReservationStatus string

const (
	ReservationNone     ReservationStatus = "none"
	ReservationReserved ReservationStatus = "reserved"
	ReservationConsumed ReservationStatus = "consumed"
	ReservationReleased ReservationStatus = "released"
	ReservationExpired  ReservationStatus = "expired"
)

type Role string

const (
	RoleSteward     Role = "steward"
	RoleMasterSmith Role = "master_smith"
	RoleSmith       Role = "smith"
	RolePatron      Role = "patron"
)

func HasAnyRole(roles []Role, allowed ...Role) bool {
	for _, r := range roles {
		if slices.Contains(allowed, r) {
			return true
		}
	}
	return false
}
