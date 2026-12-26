//go:build integration

package integration_test

import (
	"context"
	"net"
	"os"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/nats-io/nats.go"
	"github.com/nats-io/nats.go/jetstream"
	"github.com/rojoherrero/rivendell-forge-commissions/internal/adapter/materialsgrpc"
	natsadapter "github.com/rojoherrero/rivendell-forge-commissions/internal/adapter/nats"
	"github.com/rojoherrero/rivendell-forge-commissions/internal/adapter/postgres"
	"github.com/rojoherrero/rivendell-forge-commissions/internal/app"
	"github.com/rojoherrero/rivendell-forge-commissions/internal/domain"
	commonv1 "github.com/rojoherrero/rivendell-forge-commissions/internal/gen/proto/forge/common/v1"
	materialsv1 "github.com/rojoherrero/rivendell-forge-commissions/internal/gen/proto/forge/materials/v1"
	smithsv1 "github.com/rojoherrero/rivendell-forge-commissions/internal/gen/proto/forge/smiths/v1"
	"google.golang.org/grpc"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"
)

type inProcessMaterialsServer struct {
	materialsv1.UnimplementedMaterialsServiceServer
	reserved int
	consumed int
	released int
}

func (s *inProcessMaterialsServer) CheckAvailability(_ context.Context, req *materialsv1.CheckAvailabilityRequest) (*materialsv1.CheckAvailabilityResponse, error) {
	items := make([]*materialsv1.MaterialAvailabilityItem, 0, len(req.Items))
	for _, it := range req.Items {
		items = append(items, &materialsv1.MaterialAvailabilityItem{
			MaterialId: it.MaterialId, RequestedQuantity: it.Quantity, AvailableQuantity: 50, Sufficient: true, Found: true,
		})
	}
	return &materialsv1.CheckAvailabilityResponse{AllSufficient: true, Items: items}, nil
}

func (s *inProcessMaterialsServer) ReserveMaterials(_ context.Context, req *materialsv1.ReserveMaterialsRequest) (*materialsv1.ReserveMaterialsResponse, error) {
	s.reserved++
	return &materialsv1.ReserveMaterialsResponse{
		Reservation: &materialsv1.Reservation{
			ReservationId:  uuid.NewString(),
			ReservationKey: req.ReservationKey,
			CommissionId:   req.CommissionId,
			Status:         materialsv1.ReservationStatus_RESERVATION_STATUS_RESERVED,
		},
	}, nil
}

func (s *inProcessMaterialsServer) ConsumeReservation(_ context.Context, req *materialsv1.ConsumeReservationRequest) (*materialsv1.ConsumeReservationResponse, error) {
	s.consumed++
	return &materialsv1.ConsumeReservationResponse{Reservation: &materialsv1.Reservation{ReservationId: req.ReservationId, Status: materialsv1.ReservationStatus_RESERVATION_STATUS_CONSUMED}}, nil
}

func (s *inProcessMaterialsServer) ReleaseReservation(_ context.Context, req *materialsv1.ReleaseReservationRequest) (*materialsv1.ReleaseReservationResponse, error) {
	s.released++
	return &materialsv1.ReleaseReservationResponse{Reservation: &materialsv1.Reservation{ReservationId: req.ReservationId, Status: materialsv1.ReservationStatus_RESERVATION_STATUS_RELEASED}}, nil
}

func TestCommissionsPostgresNATSAndGRPCIntegration(t *testing.T) {
	dbURL := os.Getenv("DATABASE_URL")
	natsURL := os.Getenv("NATS_URL")
	if dbURL == "" || natsURL == "" {
		t.Skip("DATABASE_URL and NATS_URL must be set for integration tests")
	}

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	pool, err := pgxpool.New(ctx, dbURL)
	if err != nil {
		t.Fatalf("pgxpool.New: %v", err)
	}
	defer pool.Close()

	if err := postgres.RunMigrations(ctx, pool); err != nil {
		t.Fatalf("RunMigrations: %v", err)
	}

	nc, err := nats.Connect(natsURL)
	if err != nil {
		t.Fatalf("nats.Connect: %v", err)
	}
	defer nc.Close()

	js, err := jetstream.New(nc)
	if err != nil {
		t.Fatalf("jetstream.New: %v", err)
	}
	if err := natsadapter.EnsureStreams(ctx, js, "FORGE_COMMISSIONS", "FORGE_DLQ"); err != nil {
		t.Fatalf("EnsureStreams: %v", err)
	}
	_, _ = js.CreateOrUpdateStream(ctx, jetstream.StreamConfig{Name: "FORGE_SMITHS", Subjects: []string{"forge.smiths.v1.>"}})
	_, _ = js.CreateOrUpdateStream(ctx, jetstream.StreamConfig{Name: "FORGE_MATERIALS", Subjects: []string{"forge.materials.v1.>"}})

	// Start in-process gRPC MaterialsService server
	lis, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("net.Listen: %v", err)
	}
	grpcSrv := grpc.NewServer()
	matSrv := &inProcessMaterialsServer{}
	materialsv1.RegisterMaterialsServiceServer(grpcSrv, matSrv)
	go func() { _ = grpcSrv.Serve(lis) }()
	defer grpcSrv.Stop()

	matClient, err := materialsgrpc.Dial(lis.Addr().String(), 3*time.Second)
	if err != nil {
		t.Fatalf("materialsgrpc.Dial: %v", err)
	}
	defer func() { _ = matClient.Close() }()

	pub := natsadapter.NewPublisher(js, "FORGE_COMMISSIONS", "FORGE_DLQ")
	relay := postgres.NewOutboxRelay(postgres.NewOutboxStore(pool), pub, postgres.OutboxRelayConfig{PollInterval: 50 * time.Millisecond}, nil)
	uow := postgres.NewUnitOfWork(pool, natsadapter.EncodeEvent, relay.Notify)
	svc := app.NewCommissionService(uow, postgres.NewCommissionRepo(pool), postgres.NewSmithProjectionRepo(pool), matClient, app.SystemClock{}, nil)
	syncSvc := app.NewEventSyncService(uow, app.SystemClock{})

	runCtx, stopBg := context.WithCancel(ctx)
	defer stopBg()
	go relay.Run(runCtx)
	go natsadapter.NewPullConsumer(js, natsadapter.ConsumerConfig{Stream: "FORGE_SMITHS", Durable: "commissions-smiths-it", FilterSubject: "forge.smiths.v1.>", MaxDeliver: 3, NakDelay: 100 * time.Millisecond}, syncSvc, pub, nil).Run(runCtx)
	go natsadapter.NewPullConsumer(js, natsadapter.ConsumerConfig{Stream: "FORGE_MATERIALS", Durable: "commissions-materials-it", FilterSubject: "forge.materials.v1.released", MaxDeliver: 3, NakDelay: 100 * time.Millisecond}, syncSvc, pub, nil).Run(runCtx)

	// 1. Publish SmithOnboarded to FORGE_SMITHS and verify projection hydration
	smithID := uuid.New()
	smithPayload, _ := proto.Marshal(&smithsv1.SmithOnboarded{
		Metadata:     &commonv1.EventMetadata{EventId: uuid.NewString(), EventType: "forge.smiths.v1.onboarded", OccurredAt: timestamppb.Now(), Producer: "rivendell-forge-smiths"},
		IdentityId:   smithID.String(),
		DisplayName:  "Celebrimbor",
		Rank:         smithsv1.Rank_RANK_MASTER,
		Availability: smithsv1.Availability_AVAILABILITY_AVAILABLE,
	})
	if _, err := js.Publish(ctx, "forge.smiths.v1.onboarded", smithPayload); err != nil {
		t.Fatalf("publish SmithOnboarded: %v", err)
	}

	steward := app.Actor{UserID: uuid.New(), Roles: []domain.Role{domain.RoleSteward}}
	deadline := time.Now().Add(5 * time.Second)
	for {
		list, err := svc.ListProjectedSmiths(ctx, steward, domain.SmithProjectionFilter{})
		if err == nil && len(list) > 0 && list[0].IdentityID == smithID {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for smith_projections hydration")
		}
		time.Sleep(50 * time.Millisecond)
	}

	// 2. Submit -> Approve (v1 Reserve) -> Expire via FORGE_MATERIALS -> Re-Approve (v2 Reserve) -> Start (Consume) -> Complete
	matID := uuid.New()
	c, err := svc.SubmitCommission(ctx, steward, app.SubmitCommissionInput{
		Title:             "Reforge Narsil",
		ItemCategory:      domain.CategoryBlades,
		Priority:          domain.PriorityRoyal,
		RequiredMaterials: []domain.MaterialRequirement{{MaterialID: matID, Quantity: 2}},
	})
	if err != nil {
		t.Fatalf("SubmitCommission: %v", err)
	}

	quote := int64(2500)
	c, err = svc.ApproveCommission(ctx, steward, c.ID, app.ApproveCommissionInput{QuotedAmount: &quote, AssignedSmithID: &smithID})
	if err != nil || c.Status != domain.StatusApproved || c.ReservationAttempt != 1 {
		t.Fatalf("Approve v1: %+v err=%v", c, err)
	}

	// Publish MaterialsReleased(expired=true) -> transitions to materials_expired
	relPayload, _ := proto.Marshal(&materialsv1.MaterialsReleased{
		Metadata:      &commonv1.EventMetadata{EventId: uuid.NewString(), EventType: "forge.materials.v1.released", OccurredAt: timestamppb.Now(), Producer: "rivendell-forge-materials"},
		ReservationId: c.ReservationID.String(),
		CommissionId:  c.ID.String(),
		Expired:       true,
		Reason:        "ttl expired",
	})
	if _, err := js.Publish(ctx, "forge.materials.v1.released", relPayload); err != nil {
		t.Fatalf("publish MaterialsReleased: %v", err)
	}

	deadline = time.Now().Add(5 * time.Second)
	for {
		cur, err := svc.GetCommission(ctx, steward, c.ID)
		if err == nil && cur.Status == domain.StatusMaterialsExpired {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for materials_expired transition")
		}
		time.Sleep(50 * time.Millisecond)
	}

	c, err = svc.ApproveCommission(ctx, steward, c.ID, app.ApproveCommissionInput{})
	if err != nil || c.ReservationAttempt != 2 {
		t.Fatalf("Re-Approve v2: %+v err=%v", c, err)
	}
	c, err = svc.StartCommission(ctx, steward, c.ID)
	if err != nil || c.Status != domain.StatusInProgress {
		t.Fatalf("StartCommission: %+v err=%v", c, err)
	}
	c, err = svc.CompleteCommission(ctx, steward, c.ID, "Forged cleanly")
	if err != nil || c.Status != domain.StatusCompleted {
		t.Fatalf("CompleteCommission: %+v err=%v", c, err)
	}

	// 3. Submit + Approve + Cancel (Release)
	c2, err := svc.SubmitCommission(ctx, steward, app.SubmitCommissionInput{
		Title:             "Cancelled Shield",
		ItemCategory:      domain.CategoryArmor,
		RequiredMaterials: []domain.MaterialRequirement{{MaterialID: matID, Quantity: 1}},
	})
	if err != nil {
		t.Fatalf("Submit c2: %v", err)
	}
	c2, err = svc.ApproveCommission(ctx, steward, c2.ID, app.ApproveCommissionInput{})
	if err != nil {
		t.Fatalf("Approve c2: %v", err)
	}
	c2, err = svc.CancelCommission(ctx, steward, c2.ID, "patron withdrew")
	if err != nil || c2.Status != domain.StatusCancelled || c2.ReservationStatus != domain.ReservationReleased {
		t.Fatalf("Cancel c2: %+v err=%v", c2, err)
	}

	// Verify gRPC counts and outbox events published to FORGE_COMMISSIONS
	if matSrv.reserved != 3 || matSrv.consumed != 1 || matSrv.released != 1 {
		t.Fatalf("unexpected gRPC call counts: reserved=%d consumed=%d released=%d", matSrv.reserved, matSrv.consumed, matSrv.released)
	}

	deadline = time.Now().Add(5 * time.Second)
	for {
		st, err := js.Stream(ctx, "FORGE_COMMISSIONS")
		if err == nil {
			info, _ := st.Info(ctx)
			if info != nil && info.State.Msgs >= 9 {
				break
			}
		}
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for FORGE_COMMISSIONS outbox events")
		}
		time.Sleep(50 * time.Millisecond)
	}

	// 4. Poison message -> routed to FORGE_DLQ
	if _, err := js.Publish(ctx, "forge.smiths.v1.onboarded", []byte{0xff, 0xfe, 0xfd}); err != nil {
		t.Fatalf("publish poison: %v", err)
	}
	deadline = time.Now().Add(5 * time.Second)
	for {
		st, err := js.Stream(ctx, "FORGE_DLQ")
		if err == nil {
			info, _ := st.Info(ctx)
			if info != nil && info.State.Msgs >= 1 {
				break
			}
		}
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for FORGE_DLQ poison routing")
		}
		time.Sleep(50 * time.Millisecond)
	}
}
