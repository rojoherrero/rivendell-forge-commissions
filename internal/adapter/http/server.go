package http

import (
	"context"
	"log/slog"
	stdhttp "net/http"

	"github.com/google/uuid"
	"github.com/rojoherrero/rivendell-forge-commissions/internal/app"
	"github.com/rojoherrero/rivendell-forge-commissions/internal/domain"
)

// CommissionUseCases is the narrow consumer-defined interface for HTTP handlers (DIP).
type CommissionUseCases interface {
	SubmitCommission(ctx context.Context, actor app.Actor, in app.SubmitCommissionInput) (domain.Commission, error)
	GetCommission(ctx context.Context, actor app.Actor, id uuid.UUID) (domain.Commission, error)
	ListCommissions(ctx context.Context, actor app.Actor, filter domain.CommissionFilter) ([]domain.Commission, int, error)
	ListProjectedSmiths(ctx context.Context, actor app.Actor, filter domain.SmithProjectionFilter) ([]domain.SmithProjection, error)
	CheckCommissionMaterials(ctx context.Context, actor app.Actor, id uuid.UUID, override []domain.MaterialRequirement) (app.MaterialsAvailabilityResult, error)
	ApproveCommission(ctx context.Context, actor app.Actor, id uuid.UUID, in app.ApproveCommissionInput) (domain.Commission, error)
	AssignSmith(ctx context.Context, actor app.Actor, id, smithID uuid.UUID) (domain.Commission, error)
	StartCommission(ctx context.Context, actor app.Actor, id uuid.UUID) (domain.Commission, error)
	CompleteCommission(ctx context.Context, actor app.Actor, id uuid.UUID, notes string) (domain.Commission, error)
	CancelCommission(ctx context.Context, actor app.Actor, id uuid.UUID, reason string) (domain.Commission, error)
}

type Server struct {
	useCases   CommissionUseCases
	verifier   app.TokenVerifier
	readyCheck func(context.Context) error
	logger     *slog.Logger
}

func NewServer(useCases CommissionUseCases, verifier app.TokenVerifier, readyCheck func(context.Context) error, logger *slog.Logger) *Server {
	if logger == nil {
		logger = slog.Default()
	}
	return &Server{
		useCases:   useCases,
		verifier:   verifier,
		readyCheck: readyCheck,
		logger:     logger,
	}
}

func (s *Server) Handler() stdhttp.Handler {
	mux := stdhttp.NewServeMux()
	mux.HandleFunc("GET /healthz", s.handleHealthz)
	mux.HandleFunc("GET /readyz", s.handleReadyz)

	mux.HandleFunc("POST /v1/commissions", s.requireAuth(s.handleSubmitCommission))
	mux.HandleFunc("GET /v1/commissions", s.requireAuth(s.handleListCommissions))
	mux.HandleFunc("GET /v1/commissions/smiths", s.requireAuth(s.handleListProjectedSmiths))
	mux.HandleFunc("GET /v1/commissions/{commission_id}", s.requireAuth(s.handleGetCommission))
	mux.HandleFunc("POST /v1/commissions/{commission_id}/check-materials", s.requireAuth(s.handleCheckMaterials))
	mux.HandleFunc("POST /v1/commissions/{commission_id}/approve", s.requireAuth(s.handleApproveCommission))
	mux.HandleFunc("POST /v1/commissions/{commission_id}/assign", s.requireAuth(s.handleAssignSmith))
	mux.HandleFunc("POST /v1/commissions/{commission_id}/start", s.requireAuth(s.handleStartCommission))
	mux.HandleFunc("POST /v1/commissions/{commission_id}/complete", s.requireAuth(s.handleCompleteCommission))
	mux.HandleFunc("POST /v1/commissions/{commission_id}/cancel", s.requireAuth(s.handleCancelCommission))

	return withRequestID(withTracing(withRequestLogging(s.logger, withRecovery(s.logger, mux))))
}
