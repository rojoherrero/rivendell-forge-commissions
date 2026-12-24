package materialsgrpc

import (
	"context"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/rojoherrero/rivendell-forge-commissions/internal/app"
	"github.com/rojoherrero/rivendell-forge-commissions/internal/domain"
	materialsv1 "github.com/rojoherrero/rivendell-forge-commissions/internal/gen/proto/forge/materials/v1"
	"go.opentelemetry.io/contrib/instrumentation/google.golang.org/grpc/otelgrpc"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/metadata"
)

// Client adapts forge.materials.v1.MaterialsServiceClient to app.MaterialsClient
// with otelgrpc W3C tracing and forwarded Bearer JWT + x-request-id metadata.
type Client struct {
	conn    *grpc.ClientConn
	rpc     materialsv1.MaterialsServiceClient
	timeout time.Duration
}

func Dial(address string, timeout time.Duration) (*Client, error) {
	if timeout <= 0 {
		timeout = 5 * time.Second
	}
	conn, err := grpc.NewClient(
		address,
		grpc.WithTransportCredentials(insecure.NewCredentials()),
		grpc.WithStatsHandler(otelgrpc.NewClientHandler()),
	)
	if err != nil {
		return nil, fmt.Errorf("dial materials gRPC %q: %w", address, err)
	}
	return &Client{
		conn:    conn,
		rpc:     materialsv1.NewMaterialsServiceClient(conn),
		timeout: timeout,
	}, nil
}

// NewFromRPC constructs a Client around an existing gRPC client (used in tests).
func NewFromRPC(rpc materialsv1.MaterialsServiceClient, timeout time.Duration) *Client {
	if timeout <= 0 {
		timeout = 5 * time.Second
	}
	return &Client{rpc: rpc, timeout: timeout}
}

func (c *Client) Close() error {
	if c.conn == nil {
		return nil
	}
	return c.conn.Close()
}

func (c *Client) CheckAvailability(ctx context.Context, items []domain.MaterialRequirement) (app.MaterialsAvailabilityResult, error) {
	rpcCtx, cancel := c.outgoingContext(ctx)
	defer cancel()

	resp, err := c.rpc.CheckAvailability(rpcCtx, &materialsv1.CheckAvailabilityRequest{
		Items: toProtoItems(items),
	})
	if err != nil {
		return app.MaterialsAvailabilityResult{}, mapGRPCError("CheckAvailability", err)
	}
	return fromProtoAvailability(resp)
}

func (c *Client) ReserveMaterials(
	ctx context.Context,
	reservationKey string,
	commissionID uuid.UUID,
	items []domain.MaterialRequirement,
	ttlSeconds int64,
	reason string,
) (app.ReserveMaterialsResult, error) {
	rpcCtx, cancel := c.outgoingContext(ctx)
	defer cancel()

	resp, err := c.rpc.ReserveMaterials(rpcCtx, &materialsv1.ReserveMaterialsRequest{
		ReservationKey: reservationKey,
		CommissionId:   commissionID.String(),
		Items:          toProtoItems(items),
		TtlSeconds:     ttlSeconds,
		Reason:         reason,
	})
	if err != nil {
		return app.ReserveMaterialsResult{}, mapGRPCError("ReserveMaterials", err)
	}
	return fromProtoReservation(resp)
}

func (c *Client) ConsumeReservation(ctx context.Context, reservationID uuid.UUID, reason string) error {
	rpcCtx, cancel := c.outgoingContext(ctx)
	defer cancel()

	_, err := c.rpc.ConsumeReservation(rpcCtx, &materialsv1.ConsumeReservationRequest{
		ReservationId: reservationID.String(),
		Reason:        reason,
	})
	return mapGRPCError("ConsumeReservation", err)
}

func (c *Client) ReleaseReservation(ctx context.Context, reservationID uuid.UUID, reason string) error {
	rpcCtx, cancel := c.outgoingContext(ctx)
	defer cancel()

	_, err := c.rpc.ReleaseReservation(rpcCtx, &materialsv1.ReleaseReservationRequest{
		ReservationId: reservationID.String(),
		Reason:        reason,
	})
	return mapGRPCError("ReleaseReservation", err)
}

func (c *Client) outgoingContext(ctx context.Context) (context.Context, context.CancelFunc) {
	md := metadata.New(nil)
	if token := app.BearerTokenFromContext(ctx); token != "" {
		md.Set("authorization", "Bearer "+token)
	}
	if reqID := app.CorrelationIDFromContext(ctx); reqID != "" {
		md.Set("x-request-id", reqID)
	}
	outCtx := metadata.NewOutgoingContext(ctx, md)
	return context.WithTimeout(outCtx, c.timeout)
}
