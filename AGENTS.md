# `rivendell-forge-commissions` Agent Guidelines

Follow the shared engineering playbook and accepted ADRs in `../rivendell-forge-docs/`:
- Playbook: `../rivendell-forge-docs/AGENTS.md`
- Slice Spec: `../rivendell-forge-docs/specs/007-commissions-service.md`
- OpenAPI Contract: `../rivendell-forge-docs/openapi/commissions-v1.yaml`
- Protobuf Contracts:
  - Emitted events: `../rivendell-forge-docs/proto/forge/commissions/v1/events.proto`
  - Internal gRPC client: `../rivendell-forge-docs/proto/forge/materials/v1/service.proto`
  - Consumed events: `../rivendell-forge-docs/proto/forge/smiths/v1/events.proto` & `../rivendell-forge-docs/proto/forge/materials/v1/events.proto`
- ADRs: `../rivendell-forge-docs/docs/adr/` (especially ADR 0003, ADR 0004, ADR 0005, ADR 0006, ADR 0008, ADR 0011, ADR 0012)

## Module Layout

Keep non-test, non-generated Go source files cohesive (one responsibility per file, hard ceiling **≤ 350 LOC**):

- **`internal/domain/`:** `commission.go`, `status.go`, `smith_projection.go`, `events.go`, `errors.go` (zero HTTP, SQL, gRPC, NATS, Protobuf, or OTel SDK imports).
- **`internal/app/`:**
  - `ports.go`, `context.go` — narrow outbound port interfaces (`UnitOfWork`, `CommissionRepository`, `SmithProjectionRepository`, `MaterialsClient`, `TokenVerifier`, `Clock`), correlation ID helpers.
  - `commission_service.go` — submit, get, list, list projected smiths, check material availability.
  - `commission_lifecycle.go` — approve/quote/reserve, assign smith, start forging (consume), complete, cancel (release).
  - `event_sync.go` — `FORGE_SMITHS` read-model projection handler and `FORGE_MATERIALS` reservation-expiry handler (transactional `processed_events` idempotency).
- **`internal/config/`:** `schema.go`, `loader.go`, `env.go`, `validate.go` — 4-layer config (`config/default.yaml` → `CONFIG_FILE` → env vars → `*_FILE` secrets), secret-redacting logs, strict `KnownFields(true)`.
- **`internal/observability/`:** `tracer.go`, `logs.go`, `propagation.go`, `log_handler.go` — OTel v1.48.0 OTLP/HTTP traces & logs (`otelslog` + `MultiHandler`), W3C propagation helpers, JSONL `trace_id`/`span_id` enrichment, silent no-op when `otlp_endpoint == ""`.
- **`internal/adapter/auth/`:** Ed25519 JWKS verifier with rate-limited refresh-on-`InvalidSignature` and outbound W3C trace header propagation.
- **`internal/adapter/materialsgrpc/`:** `google.golang.org/grpc` + `otelgrpc.NewClientHandler()` client implementing `app.MaterialsClient` with strict per-RPC deadlines and forwarded `authorization` + `x-request-id` metadata.
- **`internal/adapter/http/`:** `server.go` (narrow use-case interfaces, router, `/healthz`, `/readyz`), `dto.go`, `middleware.go`, `tracing.go`, `handlers_read.go`, `handlers_write.go`.
- **`internal/adapter/postgres/`:** `migrations/` (embedded `goose`), `queries/`, `sqlcgen/` (`emit_interface: true`), `unit_of_work.go`, `commissions_repo.go`, `smiths_repo.go`, `outbox_repo.go`, `outbox_relay.go`, `migrate.go`.
- **`internal/adapter/nats/`:** `codec.go`, `publisher.go`, `consumer_smiths.go`, `consumer_materials.go`, `dlq.go`.
- **`cmd/commissions/`:** `main.go` (wiring & graceful shutdown), `healthcheck.go` (secret-free `--healthcheck`), `daily_log.go` (UTC-rolling JSONL writer).

## Local Rules & Quality Gates

- Keep `internal/domain/` and `internal/app/` free of HTTP, `pgx`, `grpc`, `nats`, generated Protobuf, and OpenTelemetry SDK imports.
- Never edit generated files under `internal/gen/proto/` or `internal/adapter/postgres/sqlcgen/` by hand—regenerate via `make gen-proto` / `make gen-sqlc`.
- Never log plaintext DB passwords, Bearer JWTs, or secret file contents; never add hardcoded secret fallbacks.
- Keep `reservation_key` deterministic (`commission:<commission_id>:v<reservation_attempt>`) so retries are idempotent and post-expiry re-reservations never collide with expired rows in `materials`.
- Use clear, descriptive filenames (avoid cryptic abbreviations like `uow.go`; prefer `unit_of_work.go`).
- Quality gates:
  - `make vet` — `go vet ./...`
  - `make test` — `go test -race ./...`
  - `make coverage` — `go test -race -coverpkg=./internal/...,./cmd/...` filtered to `coverage/coverage.out` + `coverage/index.html` (target ≥ 80% whole-repo statements)
  - `make test-integration` — Vault-free & LGTM-free integration tests via `../rivendell-forge-docs/infra/run-with-test-infra.sh`
  - `make build-image` — multi-stage `distroless/static-debian12:nonroot` OCI build
