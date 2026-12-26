package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	stdhttp "net/http"
	"os"
	"os/signal"
	"sync"
	"syscall"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/nats-io/nats.go"
	"github.com/nats-io/nats.go/jetstream"
	"github.com/rojoherrero/rivendell-forge-commissions/internal/adapter/auth"
	httpadapter "github.com/rojoherrero/rivendell-forge-commissions/internal/adapter/http"
	"github.com/rojoherrero/rivendell-forge-commissions/internal/adapter/materialsgrpc"
	natsadapter "github.com/rojoherrero/rivendell-forge-commissions/internal/adapter/nats"
	"github.com/rojoherrero/rivendell-forge-commissions/internal/adapter/postgres"
	"github.com/rojoherrero/rivendell-forge-commissions/internal/app"
	"github.com/rojoherrero/rivendell-forge-commissions/internal/config"
	"github.com/rojoherrero/rivendell-forge-commissions/internal/observability"
)

func main() {
	healthcheck := flag.Bool("healthcheck", false, "Probe local /readyz and exit 0 if healthy")
	flag.Parse()

	if *healthcheck {
		port, err := config.LoadHealthcheckPort()
		if err != nil {
			fmt.Fprintf(os.Stderr, "healthcheck config error: %v\n", err)
			os.Exit(1)
		}
		if err := runHealthcheck(port); err != nil {
			fmt.Fprintf(os.Stderr, "healthcheck failed: %v\n", err)
			os.Exit(1)
		}
		os.Exit(0)
	}

	if err := run(); err != nil {
		fmt.Fprintf(os.Stderr, "commissions service error: %v\n", err)
		os.Exit(1)
	}
}

func run() error {
	cfg, err := config.Load()
	if err != nil {
		return fmt.Errorf("load config: %w", err)
	}

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	shutdownTrace, err := observability.InitTracing(ctx, cfg.Observability)
	if err != nil {
		return fmt.Errorf("init tracing: %w", err)
	}
	defer func() {
		shutCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = shutdownTrace(shutCtx)
	}()

	minLevel, err := cfg.Logging.SlogLevel()
	if err != nil {
		return err
	}
	otelLogHandler, shutdownLog, err := observability.InitLogging(ctx, cfg.Observability, minLevel)
	if err != nil {
		return fmt.Errorf("init otel logging: %w", err)
	}
	defer func() {
		shutCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = shutdownLog(shutCtx)
	}()

	var logWriter io.Writer = os.Stdout
	var logFile *dailyFileWriter
	if cfg.Logging.Dir != "" {
		logFile, err = newDailyFileWriter(cfg.Logging.Dir, "commissions")
		if err != nil {
			return err
		}
		defer func() { _ = logFile.Close() }()
		logWriter = io.MultiWriter(os.Stdout, logFile)
	}

	localHandler := observability.NewTraceLogHandler(slog.NewJSONHandler(logWriter, &slog.HandlerOptions{Level: minLevel}))
	logger := slog.New(observability.NewMultiHandler(localHandler, otelLogHandler))
	slog.SetDefault(logger)
	logger.Info("starting rivendell-forge-commissions", "config", cfg)

	poolCfg, err := pgxpool.ParseConfig(cfg.Database.ConnectionURL())
	if err != nil {
		return fmt.Errorf("parse database config: %w", err)
	}
	poolCfg.MaxConns = cfg.Database.MaxConnections
	pool, err := pgxpool.NewWithConfig(ctx, poolCfg)
	if err != nil {
		return fmt.Errorf("connect postgres: %w", err)
	}
	defer pool.Close()

	if err := postgres.RunMigrations(ctx, pool); err != nil {
		return err
	}

	nc, err := nats.Connect(cfg.NATS.URL, nats.Name("rivendell-forge-commissions"))
	if err != nil {
		return fmt.Errorf("connect nats: %w", err)
	}
	defer nc.Close()

	js, err := jetstream.New(nc)
	if err != nil {
		return fmt.Errorf("init jetstream: %w", err)
	}
	if err := natsadapter.EnsureStreams(ctx, js, cfg.NATS.CommissionsStream, cfg.NATS.DLQStream); err != nil {
		return err
	}

	publisher := natsadapter.NewPublisher(js, cfg.NATS.CommissionsStream, cfg.NATS.DLQStream)
	relay := postgres.NewOutboxRelay(postgres.NewOutboxStore(pool), publisher, postgres.OutboxRelayConfig{
		PollInterval:   cfg.Outbox.PollInterval.Std(),
		BatchSize:      cfg.Outbox.BatchSize,
		PublishTimeout: cfg.Outbox.PublishTimeout.Std(),
		BaseBackoff:    cfg.Outbox.BaseBackoff.Std(),
		MaxBackoff:     cfg.Outbox.MaxBackoff.Std(),
	}, logger)

	uow := postgres.NewUnitOfWork(pool, natsadapter.EncodeEvent, relay.Notify)

	materialsClient, err := materialsgrpc.Dial(cfg.MaterialsGRPC.Address, cfg.MaterialsGRPC.Timeout.Std())
	if err != nil {
		return err
	}
	defer func() { _ = materialsClient.Close() }()

	verifier := auth.NewJWKSVerifier(auth.JWKSVerifierConfig{
		JWKSURL:            cfg.Auth.JWKSURL,
		CacheTTL:           cfg.Auth.JWKSCacheTTL.Std(),
		MinRefreshInterval: cfg.Auth.JWKSMinRefreshInterval.Std(),
		HTTPTimeout:        cfg.Auth.JWKSHTTPTimeout.Std(),
		Issuer:             cfg.Auth.Issuer,
		Audience:           cfg.Auth.Audience,
		Leeway:             cfg.Auth.JWTLeeway.Std(),
	})

	commissionsRepo := postgres.NewCommissionRepo(pool)
	smithsRepo := postgres.NewSmithProjectionRepo(pool)
	commissionSvc := app.NewCommissionService(uow, commissionsRepo, smithsRepo, materialsClient, app.SystemClock{}, logger)
	eventSyncSvc := app.NewEventSyncService(uow, app.SystemClock{})

	smithsConsumer := natsadapter.NewPullConsumer(js, natsadapter.ConsumerConfig{
		Stream:        cfg.NATS.SmithsStream,
		Durable:       cfg.NATS.SmithsConsumer,
		FilterSubject: "forge.smiths.v1.>",
		MaxDeliver:    cfg.NATS.MaxDeliver,
		NakDelay:      cfg.NATS.NakDelay.Std(),
	}, eventSyncSvc, publisher, logger)

	materialsConsumer := natsadapter.NewPullConsumer(js, natsadapter.ConsumerConfig{
		Stream:        cfg.NATS.MaterialsStream,
		Durable:       cfg.NATS.MaterialsConsumer,
		FilterSubject: "forge.materials.v1.released",
		MaxDeliver:    cfg.NATS.MaxDeliver,
		NakDelay:      cfg.NATS.NakDelay.Std(),
	}, eventSyncSvc, publisher, logger)

	readyCheck := func(rctx context.Context) error {
		if err := pool.Ping(rctx); err != nil {
			return fmt.Errorf("postgres ping: %w", err)
		}
		if !nc.IsConnected() {
			return errors.New("nats disconnected")
		}
		return nil
	}

	httpServer := &stdhttp.Server{
		Addr:              fmt.Sprintf(":%d", cfg.Server.Port),
		Handler:           httpadapter.NewServer(commissionSvc, verifier, readyCheck, logger).Handler(),
		ReadHeaderTimeout: cfg.Server.ReadHeaderTimeout.Std(),
		ReadTimeout:       cfg.Server.ReadTimeout.Std(),
		WriteTimeout:      cfg.Server.WriteTimeout.Std(),
		IdleTimeout:       cfg.Server.IdleTimeout.Std(),
	}

	bgCtx, cancelBg := context.WithCancel(context.Background())
	defer cancelBg()

	var wg sync.WaitGroup
	wg.Add(3)
	go func() { defer wg.Done(); relay.Run(bgCtx) }()
	go func() { defer wg.Done(); smithsConsumer.Run(bgCtx) }()
	go func() { defer wg.Done(); materialsConsumer.Run(bgCtx) }()

	errCh := make(chan error, 1)
	go func() {
		logger.Info("http server listening", "addr", httpServer.Addr)
		if err := httpServer.ListenAndServe(); err != nil && !errors.Is(err, stdhttp.ErrServerClosed) {
			errCh <- err
		}
		close(errCh)
	}()

	select {
	case err := <-errCh:
		stop()
		cancelBg()
		wg.Wait()
		return err
	case <-ctx.Done():
		logger.Info("shutting down rivendell-forge-commissions")
		shutCtx, cancel := context.WithTimeout(context.Background(), cfg.Server.ShutdownTimeout.Std())
		defer cancel()
		if err := httpServer.Shutdown(shutCtx); err != nil {
			logger.Error("http server shutdown error", "err", err)
		}
		cancelBg()
		wg.Wait()
		return nil
	}
}
