# Slice 8 — Implementation Plan (`rivendell-forge-commissions`, Go)

> **Status:** Planned *(Not Started — awaiting Wave 0 contract freeze after Slice 7 Microfrontends)*  
> **Specs & ADRs:** [Spec 008](../../rivendell-forge-docs/specs/008-commissions-service.md), [Cross-Repo Plan](../../rivendell-forge-docs/dev/slice-8-commissions-plan.md), [ADR 0005](../../rivendell-forge-docs/docs/adr/0005-service-internal-architecture.md), [ADR 0006](../../rivendell-forge-docs/docs/adr/0006-go-service-stack-and-testing.md), [ADR 0008](../../rivendell-forge-docs/docs/adr/0008-internal-grpc-boundary.md), [ADR 0011](../../rivendell-forge-docs/docs/adr/0011-config-and-secrets-vault.md), [ADR 0012](../../rivendell-forge-docs/docs/adr/0012-opentelemetry-and-distributed-observability.md).  
> **Guardrails:** Zero HTTP/`pgx`/`grpc`/`nats`/Protobuf/OTel imports in `internal/domain/` or `internal/app/`. All non-test, non-generated Go files ≤ 350 LOC. Whole-repo statement coverage ≥ 80%.

---

## File-Level Implementation Checklist

### 1. Project Scaffolding & Code Generation
- [ ] Initialize `go.mod`, `Makefile` (`gen-proto`, `gen-sqlc`, `vet`, `test`, `coverage`, `test-integration`, `build-image`), `buf.gen.yaml`, `sqlc.yaml` (`emit_interface: true`), `.containerignore`, `Containerfile` (multi-stage static Go → `gcr.io/distroless/static-debian12:nonroot`, baking `config/default.yaml` to `/etc/forge/default.yaml`).
- [ ] Run `make gen-proto` against `../rivendell-forge-docs/proto/` generating `common/v1`, `materials/v1` (messages + gRPC client), `smiths/v1`, and `commissions/v1`.

### 2. Configuration & OpenTelemetry (`config/`, `internal/config/`, `internal/observability/`)
- [ ] `config/default.yaml` — non-secret defaults (`server`, `database`, `nats`, `outbox`, `auth`, `materials_grpc`, `logging`, `observability`).
- [ ] `internal/config/{schema,loader,env,validate}.go` + unit tests — strict `KnownFields(true)`, `CONFIG_FILE` overlay, Layer-3 env overrides (`DATABASE_*`, `NATS_*`, `JWKS_*`, `MATERIALS_GRPC_*`, `OTEL_*`), Layer-4 `DATABASE_PASSWORD_FILE` (fail-fast if missing), secret-redacting `LogValue()`/`String()`, secret-free `LoadHealthcheckPort()`.
- [ ] `internal/observability/{tracer,logs,propagation,log_handler}.go` + unit tests — OTel v1.48.0 OTLP/HTTP traces (`/v1/traces`) + `otelslog` logs (`/v1/logs`), `TraceLogHandler` + `MultiHandler`, W3C propagation helpers, silent no-op when `otlp_endpoint == ""`.

### 3. Domain Core (`internal/domain/`)
- [ ] `commission.go` & `status.go` — `Commission`, `MaterialRequirement`, `Status` (`submitted`, `approved`, `materials_expired`, `in_progress`, `completed`, `cancelled`), `Priority`, `ItemCategory`, `ReservationStatus`, deterministic `NextReservationKey()` (`commission:<id>:v<attempt>`), and pure state transition guards.
- [ ] `smith_projection.go` — `SmithProjection` (`identity_id`, `display_name`, `rank`, `availability`, `specialties`, `bio`, `active`).
- [ ] `events.go` & `errors.go` — domain event structs (`CommissionSubmitted`, `CommissionQuoted`, `CommissionApproved`, `CommissionAssigned`, `CommissionStarted`, `CommissionCompleted`, `CommissionCancelled`, `CommissionMaterialsExpired`) and typed sentinel errors.
- [ ] `domain_test.go` — exhaustive state-machine, invariant, and validation tests (target ~100% coverage).

### 4. Application Layer (`internal/app/`)
- [ ] `ports.go` & `context.go` — `UnitOfWork`, `TxRepositories`, `CommissionRepository`, `SmithProjectionRepository`, `OutboxWriter`, `MaterialsClient` (`CheckAvailability`, `ReserveMaterials`, `ConsumeReservation`, `ReleaseReservation`), `TokenVerifier`, `Clock`, correlation ID & auth bearer token context helpers.
- [ ] `commission_service.go` — `SubmitCommission`, `GetCommission` (patron ownership check), `ListCommissions` (patron scoping), `ListProjectedSmiths`, `CheckCommissionMaterials`.
- [ ] `commission_lifecycle.go` — `ApproveCommission` (quote + gRPC `ReserveMaterials` + best-effort compensating release on DB failure + `CommissionApproved`/`CommissionQuoted`), `AssignSmith` (validates active smith in projection), `StartCommission` (assigned smith/master/steward + gRPC `ConsumeReservation`), `CompleteCommission`, `CancelCommission` (role rules + gRPC `ReleaseReservation` if reserved).
- [ ] `event_sync.go` — `HandleSmithEvent` (`onboarded`/`profile_updated`/`availability_changed`/`deactivated` into `smith_projections` with `processed_events` idempotency) and `HandleMaterialsReleased` (`expired == true` → `approved` to `materials_expired` + `CommissionMaterialsExpired`).
- [ ] Unit tests (`fakes_test.go`, `commission_service_test.go`, `commission_lifecycle_test.go`, `event_sync_test.go`).

### 5. Adapters (`internal/adapter/`)
- [ ] **`auth/`:** Ed25519 JWKS verifier (`jwks.go` + `jwks_test.go`) with TTL cache, rate-limited refresh-on-`InvalidSignature`, leeway validation, and outbound W3C trace injection on JWKS HTTP fetches.
- [ ] **`materialsgrpc/`:** `client.go`, `mappers.go`, `client_test.go` — `google.golang.org/grpc` client configured with `otelgrpc.NewClientHandler()`, per-RPC `materials_grpc.timeout` deadline, outgoing `authorization` + `x-request-id` metadata, and clean gRPC status → domain error mapping (`NOT_FOUND`, `FAILED_PRECONDITION`, `UNAUTHENTICATED`, `PERMISSION_DENIED`, `DEADLINE_EXCEEDED`).
- [ ] **`postgres/`:**
  - `migrations/00001_init_commissions.sql` (`commissions`, `commission_materials`, `smith_projections`, `processed_events`, `outbox_events` with `traceparent`/`tracestate`).
  - `queries/*.sql` + `make gen-sqlc` (`sqlcgen.Querier`).
  - `unit_of_work.go`, `commissions_repo.go`, `smiths_repo.go`, `outbox_repo.go`, `outbox_relay.go` (`FOR UPDATE SKIP LOCKED` + `PRODUCER` spans), `migrate.go` + unit tests.
- [ ] **`nats/`:**
  - `codec.go` & `publisher.go` (`FORGE_COMMISSIONS` publisher with `Nats-Msg-Id` + lowercase W3C `traceparent`/`tracestate` headers).
  - `consumer_smiths.go` (`FORGE_SMITHS`, `DeliverAll`, durable `commissions-smiths-projection`, `CONSUMER` `child-of` span + DLQ routing).
  - `consumer_materials.go` (`FORGE_MATERIALS` subject `forge.materials.v1.released`, durable `commissions-materials-sync`, `CONSUMER` `child-of` span + DLQ routing).
  - `dlq.go` (`FORGE_DLQ` poison-pill & `max_deliver` handling) + unit tests.
- [ ] **`http/`:** `server.go`, `dto.go`, `middleware.go` (`withRequestID` → `withTracing` → `withRequestLogging` → `withRecovery` + JWT RBAC middleware), `tracing.go` (skip `/healthz`/`/readyz`), `handlers_read.go`, `handlers_write.go` + unit tests.

### 6. Entrypoint & Tests (`cmd/commissions/`, `internal/integration/`)
- [ ] `cmd/commissions/{main,healthcheck,daily_log}.go` + tests.
- [ ] `internal/integration/commissions_integration_test.go` (`//go:build integration`) — Vault-free & LGTM-free test against ephemeral `infra/compose.test.yml` (Postgres `:5433` + NATS `:4223`) plus in-process gRPC fake `MaterialsService` verifying migrations, `FORGE_SMITHS` projection hydration, `Approve` → `Reserve` → `Start` → `Consume` → `Complete`, `Cancel` → `Release`, `MaterialsReleased(expired)` → `materials_expired` → re-approve (`v2`), and `FORGE_COMMISSIONS` outbox publishing + `FORGE_DLQ` routing.

### 7. Verification Exit Gates
- [ ] `make vet` clean
- [ ] `make test` (`-race`) all green
- [ ] `make coverage` ≥ 80% whole-repo statements
- [ ] `make test-integration` green (Coordinator Wave 2)
- [ ] `make build-image` minimal non-root `distroless` OCI image (Coordinator Wave 3)
- [ ] Zero HTTP/`pgx`/`grpc`/`nats`/Protobuf/OTel imports in `internal/domain/` & `internal/app/`; all non-test, non-generated Go files ≤ 350 LOC
