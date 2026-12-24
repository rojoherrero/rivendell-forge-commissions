package nats

import (
	"time"

	"github.com/rojoherrero/rivendell-forge-commissions/internal/domain"
	commonv1 "github.com/rojoherrero/rivendell-forge-commissions/internal/gen/proto/forge/common/v1"
	smithsv1 "github.com/rojoherrero/rivendell-forge-commissions/internal/gen/proto/forge/smiths/v1"
)

func metaTime(meta *commonv1.EventMetadata) time.Time {
	if meta == nil || meta.GetOccurredAt() == nil {
		return time.Time{}
	}
	return meta.GetOccurredAt().AsTime().UTC()
}

func decodeRank(r smithsv1.Rank) string {
	switch r {
	case smithsv1.Rank_RANK_MASTER:
		return "master"
	case smithsv1.Rank_RANK_JOURNEYMAN:
		return "journeyman"
	default:
		return "apprentice"
	}
}

func decodeAvailability(a smithsv1.Availability) string {
	switch a {
	case smithsv1.Availability_AVAILABILITY_FORGING:
		return "forging"
	case smithsv1.Availability_AVAILABILITY_RESTING:
		return "resting"
	case smithsv1.Availability_AVAILABILITY_UNAVAILABLE:
		return "unavailable"
	default:
		return "available"
	}
}

func decodeSpecialty(s smithsv1.Specialty) domain.ItemCategory {
	switch s {
	case smithsv1.Specialty_SPECIALTY_BLADES:
		return domain.CategoryBlades
	case smithsv1.Specialty_SPECIALTY_ARMOR:
		return domain.CategoryArmor
	case smithsv1.Specialty_SPECIALTY_MITHRIL_WORK:
		return domain.CategoryMithrilWork
	case smithsv1.Specialty_SPECIALTY_RUNESMITHING:
		return domain.CategoryRunesmithing
	case smithsv1.Specialty_SPECIALTY_JEWELRY:
		return domain.CategoryJewelry
	case smithsv1.Specialty_SPECIALTY_ARCHERY_FLETCHING:
		return domain.CategoryArcheryFletching
	case smithsv1.Specialty_SPECIALTY_RESTORATION:
		return domain.CategoryRestoration
	default:
		return ""
	}
}
