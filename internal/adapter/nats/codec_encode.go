package nats

import (
	"fmt"

	"github.com/google/uuid"
	"github.com/rojoherrero/rivendell-forge-commissions/internal/adapter/postgres"
	"github.com/rojoherrero/rivendell-forge-commissions/internal/domain"
	commissionsv1 "github.com/rojoherrero/rivendell-forge-commissions/internal/gen/proto/forge/commissions/v1"
	commonv1 "github.com/rojoherrero/rivendell-forge-commissions/internal/gen/proto/forge/common/v1"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"
)

func EncodeEvent(event domain.DomainEvent) (postgres.EncodedEvent, error) {
	switch ev := event.(type) {
	case domain.CommissionSubmittedEvent:
		msg := &commissionsv1.CommissionSubmitted{
			Metadata:          toProtoMeta(ev.Metadata),
			CommissionId:      ev.CommissionID.String(),
			PatronId:          ev.PatronID.String(),
			Title:             ev.Title,
			ItemCategory:      toProtoCategory(ev.ItemCategory),
			Priority:          toProtoPriority(ev.Priority),
			RequiredMaterials: toProtoMaterials(ev.RequiredMaterials),
		}
		return marshalOutbox(ev.Metadata, msg)

	case domain.CommissionQuotedEvent:
		msg := &commissionsv1.CommissionQuoted{
			Metadata:       toProtoMeta(ev.Metadata),
			CommissionId:   ev.CommissionID.String(),
			PatronId:       ev.PatronID.String(),
			QuotedAmount:   ev.QuotedAmount,
			QuotedCurrency: ev.QuotedCurrency,
			QuotedAt:       timestamppb.New(ev.QuotedAt),
		}
		return marshalOutbox(ev.Metadata, msg)

	case domain.CommissionApprovedEvent:
		msg := &commissionsv1.CommissionApproved{
			Metadata:          toProtoMeta(ev.Metadata),
			CommissionId:      ev.CommissionID.String(),
			PatronId:          ev.PatronID.String(),
			ApprovedBy:        ev.ApprovedBy.String(),
			AssignedSmithId:   optUUIDString(ev.AssignedSmithID),
			ReservationId:     optUUIDString(ev.ReservationID),
			ReservationKey:    ev.ReservationKey,
			RequiredMaterials: toProtoMaterials(ev.RequiredMaterials),
		}
		return marshalOutbox(ev.Metadata, msg)

	case domain.CommissionAssignedEvent:
		msg := &commissionsv1.CommissionAssigned{
			Metadata:        toProtoMeta(ev.Metadata),
			CommissionId:    ev.CommissionID.String(),
			AssignedSmithId: ev.AssignedSmithID.String(),
			PreviousSmithId: optUUIDString(ev.PreviousSmithID),
		}
		return marshalOutbox(ev.Metadata, msg)

	case domain.CommissionStartedEvent:
		msg := &commissionsv1.CommissionStarted{
			Metadata:        toProtoMeta(ev.Metadata),
			CommissionId:    ev.CommissionID.String(),
			AssignedSmithId: ev.AssignedSmithID.String(),
			ReservationId:   optUUIDString(ev.ReservationID),
		}
		return marshalOutbox(ev.Metadata, msg)

	case domain.CommissionCompletedEvent:
		msg := &commissionsv1.CommissionCompleted{
			Metadata:        toProtoMeta(ev.Metadata),
			CommissionId:    ev.CommissionID.String(),
			PatronId:        ev.PatronID.String(),
			AssignedSmithId: ev.AssignedSmithID.String(),
			CompletionNotes: ev.CompletionNotes,
		}
		return marshalOutbox(ev.Metadata, msg)

	case domain.CommissionCancelledEvent:
		msg := &commissionsv1.CommissionCancelled{
			Metadata:       toProtoMeta(ev.Metadata),
			CommissionId:   ev.CommissionID.String(),
			PatronId:       ev.PatronID.String(),
			PreviousStatus: string(ev.PreviousStatus),
			ReservationId:  optUUIDString(ev.ReservationID),
			Reason:         ev.Reason,
		}
		return marshalOutbox(ev.Metadata, msg)

	case domain.CommissionMaterialsExpiredEvent:
		msg := &commissionsv1.CommissionMaterialsExpired{
			Metadata:       toProtoMeta(ev.Metadata),
			CommissionId:   ev.CommissionID.String(),
			ReservationId:  ev.ReservationID.String(),
			ReservationKey: ev.ReservationKey,
			Reason:         ev.Reason,
		}
		return marshalOutbox(ev.Metadata, msg)

	default:
		return postgres.EncodedEvent{}, fmt.Errorf("unsupported domain event type %T", event)
	}
}

func marshalOutbox(meta domain.EventMetadata, msg proto.Message) (postgres.EncodedEvent, error) {
	payload, err := proto.Marshal(msg)
	if err != nil {
		return postgres.EncodedEvent{}, fmt.Errorf("marshal protobuf %s: %w", meta.EventType, err)
	}
	return postgres.EncodedEvent{
		EventID:       meta.EventID,
		Subject:       meta.EventType,
		Payload:       payload,
		CorrelationID: meta.CorrelationID,
		CausationID:   meta.CausationID,
	}, nil
}

func toProtoMeta(m domain.EventMetadata) *commonv1.EventMetadata {
	return &commonv1.EventMetadata{
		EventId:       m.EventID.String(),
		EventType:     m.EventType,
		OccurredAt:    timestamppb.New(m.OccurredAt),
		Producer:      m.Producer,
		CorrelationId: m.CorrelationID,
		CausationId:   m.CausationID,
	}
}

func toProtoMaterials(items []domain.MaterialRequirement) []*commissionsv1.CommissionMaterial {
	out := make([]*commissionsv1.CommissionMaterial, 0, len(items))
	for _, it := range items {
		out = append(out, &commissionsv1.CommissionMaterial{
			MaterialId: it.MaterialID.String(),
			Quantity:   it.Quantity,
		})
	}
	return out
}

func toProtoCategory(c domain.ItemCategory) commissionsv1.ItemCategory {
	switch c {
	case domain.CategoryBlades:
		return commissionsv1.ItemCategory_ITEM_CATEGORY_BLADES
	case domain.CategoryArmor:
		return commissionsv1.ItemCategory_ITEM_CATEGORY_ARMOR
	case domain.CategoryMithrilWork:
		return commissionsv1.ItemCategory_ITEM_CATEGORY_MITHRIL_WORK
	case domain.CategoryRunesmithing:
		return commissionsv1.ItemCategory_ITEM_CATEGORY_RUNESMITHING
	case domain.CategoryJewelry:
		return commissionsv1.ItemCategory_ITEM_CATEGORY_JEWELRY
	case domain.CategoryArcheryFletching:
		return commissionsv1.ItemCategory_ITEM_CATEGORY_ARCHERY_FLETCHING
	case domain.CategoryRestoration:
		return commissionsv1.ItemCategory_ITEM_CATEGORY_RESTORATION
	default:
		return commissionsv1.ItemCategory_ITEM_CATEGORY_UNSPECIFIED
	}
}

func toProtoPriority(p domain.Priority) commissionsv1.Priority {
	switch p {
	case domain.PriorityStandard:
		return commissionsv1.Priority_PRIORITY_STANDARD
	case domain.PriorityUrgent:
		return commissionsv1.Priority_PRIORITY_URGENT
	case domain.PriorityRoyal:
		return commissionsv1.Priority_PRIORITY_ROYAL
	default:
		return commissionsv1.Priority_PRIORITY_UNSPECIFIED
	}
}

func optUUIDString(id *uuid.UUID) string {
	if id == nil {
		return ""
	}
	return id.String()
}
