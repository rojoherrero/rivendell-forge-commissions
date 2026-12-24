package materialsgrpc

import (
	"context"
	"errors"
	"net"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/rojoherrero/rivendell-forge-commissions/internal/app"
	"github.com/rojoherrero/rivendell-forge-commissions/internal/domain"
	materialsv1 "github.com/rojoherrero/rivendell-forge-commissions/internal/gen/proto/forge/materials/v1"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/timestamppb"
)

type fakeMaterialsGRPCServer struct {
	materialsv1.UnimplementedMaterialsServiceServer
	lastAuth  string
	lastReqID string
	forceCode codes.Code
}

func (f *fakeMaterialsGRPCServer) captureMD(ctx context.Context) {
	if md, ok := metadata.FromIncomingContext(ctx); ok {
		if v := md.Get("authorization"); len(v) > 0 {
			f.lastAuth = v[0]
		}
		if v := md.Get("x-request-id"); len(v) > 0 {
			f.lastReqID = v[0]
		}
	}
}

func (f *fakeMaterialsGRPCServer) CheckAvailability(ctx context.Context, req *materialsv1.CheckAvailabilityRequest) (*materialsv1.CheckAvailabilityResponse, error) {
	f.captureMD(ctx)
	if f.forceCode != codes.OK {
		return nil, status.Error(f.forceCode, "forced error")
	}
	items := make([]*materialsv1.MaterialAvailabilityItem, 0, len(req.Items))
	for _, it := range req.Items {
		items = append(items, &materialsv1.MaterialAvailabilityItem{
			MaterialId:        it.MaterialId,
			RequestedQuantity: it.Quantity,
			AvailableQuantity: it.Quantity + 5,
			Sufficient:        true,
			Found:             true,
		})
	}
	return &materialsv1.CheckAvailabilityResponse{AllSufficient: true, Items: items}, nil
}

func (f *fakeMaterialsGRPCServer) ReserveMaterials(ctx context.Context, req *materialsv1.ReserveMaterialsRequest) (*materialsv1.ReserveMaterialsResponse, error) {
	f.captureMD(ctx)
	if f.forceCode != codes.OK {
		return nil, status.Error(f.forceCode, "forced error")
	}
	exp := time.Now().UTC().Add(time.Hour)
	return &materialsv1.ReserveMaterialsResponse{
		Reservation: &materialsv1.Reservation{
			ReservationId:  uuid.NewString(),
			ReservationKey: req.ReservationKey,
			CommissionId:   req.CommissionId,
			Status:         materialsv1.ReservationStatus_RESERVATION_STATUS_RESERVED,
			ExpiresAt:      timestamppb.New(exp),
		},
		AlreadyExisted: false,
	}, nil
}

func (f *fakeMaterialsGRPCServer) ConsumeReservation(ctx context.Context, _ *materialsv1.ConsumeReservationRequest) (*materialsv1.ConsumeReservationResponse, error) {
	f.captureMD(ctx)
	if f.forceCode != codes.OK {
		return nil, status.Error(f.forceCode, "forced error")
	}
	return &materialsv1.ConsumeReservationResponse{Reservation: &materialsv1.Reservation{}}, nil
}

func (f *fakeMaterialsGRPCServer) ReleaseReservation(ctx context.Context, _ *materialsv1.ReleaseReservationRequest) (*materialsv1.ReleaseReservationResponse, error) {
	f.captureMD(ctx)
	if f.forceCode != codes.OK {
		return nil, status.Error(f.forceCode, "forced error")
	}
	return &materialsv1.ReleaseReservationResponse{Reservation: &materialsv1.Reservation{}}, nil
}

func TestMaterialsGRPCClientRoundTripAndErrorMapping(t *testing.T) {
	lis, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	srv := grpc.NewServer()
	fake := &fakeMaterialsGRPCServer{}
	materialsv1.RegisterMaterialsServiceServer(srv, fake)
	go func() { _ = srv.Serve(lis) }()
	defer srv.Stop()

	client, err := Dial(lis.Addr().String(), 3*time.Second)
	if err != nil {
		t.Fatalf("Dial: %v", err)
	}
	defer func() { _ = client.Close() }()

	ctx := app.WithBearerToken(app.WithCorrelationID(context.Background(), "corr-42"), "jwt-abc")
	matID := uuid.New()
	commID := uuid.New()

	avail, err := client.CheckAvailability(ctx, []domain.MaterialRequirement{{MaterialID: matID, Quantity: 3}})
	if err != nil || !avail.AllSufficient || fake.lastAuth != "Bearer jwt-abc" || fake.lastReqID != "corr-42" {
		t.Fatalf("CheckAvailability: avail=%+v err=%v auth=%q reqID=%q", avail, err, fake.lastAuth, fake.lastReqID)
	}

	res, err := client.ReserveMaterials(ctx, "commission:"+commID.String()+":v1", commID, []domain.MaterialRequirement{{MaterialID: matID, Quantity: 3}}, 3600, "test")
	if err != nil || res.Status != domain.ReservationReserved || res.ExpiresAt == nil {
		t.Fatalf("ReserveMaterials: %+v err=%v", res, err)
	}
	if err := client.ConsumeReservation(ctx, res.ReservationID, "start"); err != nil {
		t.Fatalf("ConsumeReservation: %v", err)
	}
	if err := client.ReleaseReservation(ctx, res.ReservationID, "cancel"); err != nil {
		t.Fatalf("ReleaseReservation: %v", err)
	}

	// Verify status code -> domain error mapping
	cases := []struct {
		code codes.Code
		want error
	}{
		{codes.InvalidArgument, domain.ErrValidation},
		{codes.NotFound, domain.ErrNotFound},
		{codes.FailedPrecondition, domain.ErrConflict},
		{codes.Unauthenticated, domain.ErrUnauthorized},
		{codes.PermissionDenied, domain.ErrForbidden},
		{codes.Unavailable, domain.ErrUpstreamFailure},
	}
	for _, tc := range cases {
		fake.forceCode = tc.code
		if _, err := client.CheckAvailability(ctx, nil); !errors.Is(err, tc.want) {
			t.Fatalf("code %v: expected %v, got %v", tc.code, tc.want, err)
		}
	}

	// Cover helper constructor and reservation status mappings
	wrapped := NewFromRPC(nil, 0)
	if err := wrapped.Close(); err != nil {
		t.Fatalf("Close nil conn: %v", err)
	}
	for _, st := range []materialsv1.ReservationStatus{
		materialsv1.ReservationStatus_RESERVATION_STATUS_RESERVED,
		materialsv1.ReservationStatus_RESERVATION_STATUS_CONSUMED,
		materialsv1.ReservationStatus_RESERVATION_STATUS_RELEASED,
		materialsv1.ReservationStatus_RESERVATION_STATUS_EXPIRED,
		materialsv1.ReservationStatus_RESERVATION_STATUS_UNSPECIFIED,
	} {
		_ = mapProtoReservationStatus(st)
	}
}
