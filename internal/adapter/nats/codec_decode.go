package nats

import (
	"fmt"

	"github.com/google/uuid"
	"github.com/rojoherrero/rivendell-forge-commissions/internal/domain"
	commonv1 "github.com/rojoherrero/rivendell-forge-commissions/internal/gen/proto/forge/common/v1"
	materialsv1 "github.com/rojoherrero/rivendell-forge-commissions/internal/gen/proto/forge/materials/v1"
	smithsv1 "github.com/rojoherrero/rivendell-forge-commissions/internal/gen/proto/forge/smiths/v1"
	"google.golang.org/protobuf/proto"
)

func DecodeSmithOnboarded(payload []byte) (domain.SmithOnboardedEvent, error) {
	var msg smithsv1.SmithOnboarded
	if err := proto.Unmarshal(payload, &msg); err != nil {
		return domain.SmithOnboardedEvent{}, fmt.Errorf("unmarshal SmithOnboarded: %w", err)
	}
	eventID, err := parseEventID(msg.GetMetadata())
	if err != nil {
		return domain.SmithOnboardedEvent{}, err
	}
	identityID, err := uuid.Parse(msg.GetIdentityId())
	if err != nil {
		return domain.SmithOnboardedEvent{}, fmt.Errorf("invalid identity_id: %w", err)
	}
	return domain.SmithOnboardedEvent{
		EventID:      eventID,
		OccurredAt:   metaTime(msg.GetMetadata()),
		IdentityID:   identityID,
		DisplayName:  msg.GetDisplayName(),
		Rank:         decodeRank(msg.GetRank()),
		Availability: decodeAvailability(msg.GetAvailability()),
	}, nil
}

func DecodeSmithProfileUpdated(payload []byte) (domain.SmithProfileUpdatedEvent, error) {
	var msg smithsv1.SmithProfileUpdated
	if err := proto.Unmarshal(payload, &msg); err != nil {
		return domain.SmithProfileUpdatedEvent{}, fmt.Errorf("unmarshal SmithProfileUpdated: %w", err)
	}
	eventID, err := parseEventID(msg.GetMetadata())
	if err != nil {
		return domain.SmithProfileUpdatedEvent{}, err
	}
	identityID, err := uuid.Parse(msg.GetIdentityId())
	if err != nil {
		return domain.SmithProfileUpdatedEvent{}, fmt.Errorf("invalid identity_id: %w", err)
	}
	specs := make([]domain.ItemCategory, 0, len(msg.GetSpecialties()))
	for _, s := range msg.GetSpecialties() {
		if c := decodeSpecialty(s); c != "" {
			specs = append(specs, c)
		}
	}
	return domain.SmithProfileUpdatedEvent{
		EventID:     eventID,
		OccurredAt:  metaTime(msg.GetMetadata()),
		IdentityID:  identityID,
		DisplayName: msg.GetDisplayName(),
		Rank:        decodeRank(msg.GetRank()),
		Specialties: specs,
		Bio:         msg.GetBio(),
	}, nil
}

func DecodeSmithAvailabilityChanged(payload []byte) (domain.SmithAvailabilityChangedEvent, error) {
	var msg smithsv1.SmithAvailabilityChanged
	if err := proto.Unmarshal(payload, &msg); err != nil {
		return domain.SmithAvailabilityChangedEvent{}, fmt.Errorf("unmarshal SmithAvailabilityChanged: %w", err)
	}
	eventID, err := parseEventID(msg.GetMetadata())
	if err != nil {
		return domain.SmithAvailabilityChangedEvent{}, err
	}
	identityID, err := uuid.Parse(msg.GetIdentityId())
	if err != nil {
		return domain.SmithAvailabilityChangedEvent{}, fmt.Errorf("invalid identity_id: %w", err)
	}
	return domain.SmithAvailabilityChangedEvent{
		EventID:             eventID,
		OccurredAt:          metaTime(msg.GetMetadata()),
		IdentityID:          identityID,
		CurrentAvailability: decodeAvailability(msg.GetCurrentAvailability()),
	}, nil
}

func DecodeSmithDeactivated(payload []byte) (domain.SmithDeactivatedEvent, error) {
	var msg smithsv1.SmithDeactivated
	if err := proto.Unmarshal(payload, &msg); err != nil {
		return domain.SmithDeactivatedEvent{}, fmt.Errorf("unmarshal SmithDeactivated: %w", err)
	}
	eventID, err := parseEventID(msg.GetMetadata())
	if err != nil {
		return domain.SmithDeactivatedEvent{}, err
	}
	identityID, err := uuid.Parse(msg.GetIdentityId())
	if err != nil {
		return domain.SmithDeactivatedEvent{}, fmt.Errorf("invalid identity_id: %w", err)
	}
	return domain.SmithDeactivatedEvent{
		EventID:    eventID,
		OccurredAt: metaTime(msg.GetMetadata()),
		IdentityID: identityID,
		Reason:     msg.GetReason(),
	}, nil
}

func DecodeMaterialsReleased(payload []byte) (domain.MaterialsReleasedEvent, error) {
	var msg materialsv1.MaterialsReleased
	if err := proto.Unmarshal(payload, &msg); err != nil {
		return domain.MaterialsReleasedEvent{}, fmt.Errorf("unmarshal MaterialsReleased: %w", err)
	}
	eventID, err := parseEventID(msg.GetMetadata())
	if err != nil {
		return domain.MaterialsReleasedEvent{}, err
	}
	resID, err := uuid.Parse(msg.GetReservationId())
	if err != nil {
		return domain.MaterialsReleasedEvent{}, fmt.Errorf("invalid reservation_id: %w", err)
	}
	commID, _ := uuid.Parse(msg.GetCommissionId())
	return domain.MaterialsReleasedEvent{
		EventID:       eventID,
		CorrelationID: msg.GetMetadata().GetCorrelationId(),
		OccurredAt:    metaTime(msg.GetMetadata()),
		ReservationID: resID,
		CommissionID:  commID,
		Reason:        msg.GetReason(),
		Expired:       msg.GetExpired(),
	}, nil
}

func parseEventID(meta *commonv1.EventMetadata) (uuid.UUID, error) {
	if meta == nil || meta.GetEventId() == "" {
		return uuid.Nil, fmt.Errorf("missing metadata.event_id")
	}
	id, err := uuid.Parse(meta.GetEventId())
	if err != nil {
		return uuid.Nil, fmt.Errorf("invalid metadata.event_id: %w", err)
	}
	return id, nil
}
