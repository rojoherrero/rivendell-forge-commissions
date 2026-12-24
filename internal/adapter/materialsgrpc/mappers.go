package materialsgrpc

import (
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/rojoherrero/rivendell-forge-commissions/internal/app"
	"github.com/rojoherrero/rivendell-forge-commissions/internal/domain"
	materialsv1 "github.com/rojoherrero/rivendell-forge-commissions/internal/gen/proto/forge/materials/v1"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

func toProtoItems(items []domain.MaterialRequirement) []*materialsv1.MaterialQuantity {
	out := make([]*materialsv1.MaterialQuantity, 0, len(items))
	for _, item := range items {
		out = append(out, &materialsv1.MaterialQuantity{
			MaterialId: item.MaterialID.String(),
			Quantity:   item.Quantity,
		})
	}
	return out
}

func fromProtoAvailability(resp *materialsv1.CheckAvailabilityResponse) (app.MaterialsAvailabilityResult, error) {
	items := make([]app.MaterialsAvailabilityItem, 0, len(resp.GetItems()))
	for _, it := range resp.GetItems() {
		id, err := uuid.Parse(it.GetMaterialId())
		if err != nil {
			return app.MaterialsAvailabilityResult{}, fmt.Errorf("invalid material_id in gRPC response: %w", err)
		}
		items = append(items, app.MaterialsAvailabilityItem{
			MaterialID:        id,
			RequestedQuantity: it.GetRequestedQuantity(),
			AvailableQuantity: it.GetAvailableQuantity(),
			Sufficient:        it.GetSufficient(),
			Found:             it.GetFound(),
		})
	}
	return app.MaterialsAvailabilityResult{
		AllSufficient: resp.GetAllSufficient(),
		Items:         items,
	}, nil
}

func fromProtoReservation(resp *materialsv1.ReserveMaterialsResponse) (app.ReserveMaterialsResult, error) {
	r := resp.GetReservation()
	if r == nil {
		return app.ReserveMaterialsResult{}, fmt.Errorf("%w: materials gRPC returned empty reservation", domain.ErrUpstreamFailure)
	}
	id, err := uuid.Parse(r.GetReservationId())
	if err != nil {
		return app.ReserveMaterialsResult{}, fmt.Errorf("%w: invalid reservation_id %q", domain.ErrUpstreamFailure, r.GetReservationId())
	}
	var expiresAt *time.Time
	if r.GetExpiresAt() != nil {
		t := r.GetExpiresAt().AsTime().UTC()
		expiresAt = &t
	}
	return app.ReserveMaterialsResult{
		ReservationID:  id,
		ReservationKey: r.GetReservationKey(),
		Status:         mapProtoReservationStatus(r.GetStatus()),
		ExpiresAt:      expiresAt,
		AlreadyExisted: resp.GetAlreadyExisted(),
	}, nil
}

func mapProtoReservationStatus(s materialsv1.ReservationStatus) domain.ReservationStatus {
	switch s {
	case materialsv1.ReservationStatus_RESERVATION_STATUS_RESERVED:
		return domain.ReservationReserved
	case materialsv1.ReservationStatus_RESERVATION_STATUS_CONSUMED:
		return domain.ReservationConsumed
	case materialsv1.ReservationStatus_RESERVATION_STATUS_RELEASED:
		return domain.ReservationReleased
	case materialsv1.ReservationStatus_RESERVATION_STATUS_EXPIRED:
		return domain.ReservationExpired
	default:
		return domain.ReservationNone
	}
}

func mapGRPCError(op string, err error) error {
	if err == nil {
		return nil
	}
	st, ok := status.FromError(err)
	if !ok {
		return fmt.Errorf("%w: materials %s: %v", domain.ErrUpstreamFailure, op, err)
	}
	msg := st.Message()
	switch st.Code() {
	case codes.InvalidArgument:
		return fmt.Errorf("%w: %s", domain.ErrValidation, msg)
	case codes.NotFound:
		return fmt.Errorf("%w: %s", domain.ErrNotFound, msg)
	case codes.FailedPrecondition, codes.AlreadyExists, codes.Aborted:
		return fmt.Errorf("%w: %s", domain.ErrConflict, msg)
	case codes.Unauthenticated:
		return fmt.Errorf("%w: %s", domain.ErrUnauthorized, msg)
	case codes.PermissionDenied:
		return fmt.Errorf("%w: %s", domain.ErrForbidden, msg)
	default:
		return fmt.Errorf("%w: materials %s (%s): %s", domain.ErrUpstreamFailure, op, st.Code(), msg)
	}
}
