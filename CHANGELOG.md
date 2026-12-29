# Changelog — `rivendell-forge-commissions`

Reverse-chronological record of completed slices, refactors, verification results, and metrics for the Commissions Service (Go).

---

## 2026-12-29 — Slice 21 Wave 5 Complete: Host-Native Local Run Target (`make run-local`)

### Summary of Changes
- **Local Run Target (`Makefile`):** Added `LOCAL_DATABASE_PASSWORD ?= commissions_dev_pass` and `.PHONY` target `run-local` running `DATABASE_PASSWORD="$(LOCAL_DATABASE_PASSWORD)" go run ./cmd/commissions` against `config/default.yaml` defaults (Postgres `localhost:5432`, NATS `nats://localhost:4222`, `identity` JWKS `http://localhost:8081/.well-known/jwks.json`, `materials` gRPC `localhost:9093`).
- **Documentation (`README.md`):** Documented host-native local run workflow using `../rivendell-forge-docs/infra/up.sh --deps-only` and `make run-local`.

### Verification & Metrics
- **Checks:** `make -n run-local` expands `DATABASE_PASSWORD="commissions_dev_pass" go run ./cmd/commissions`; `make vet` clean.

---

## 2026-12-27 — Slice 11 Wave 2 Complete: Go Mutation Testing (`gremlins`, 97.7% Efficacy)

### Summary of Changes
- **Mutation Testing Tooling (`.gremlins.yaml`, `Makefile`):** Wired host-native `gremlins` (`v0.10.2`) with `threshold.efficacy: 85` and JSON report output (`mutants/gremlins-report.json`) scoped to `./internal/domain/...`, `./internal/app/...`, `./internal/adapter/auth/...`, and `./internal/config/...`. Added `make mutants` (enforcing `>= 85%` efficacy and updating the `README.md` `![Mutation]` badge via `../rivendell-forge-docs/scripts/update-mutation-badge.sh`) and `make mutants-diff` (`--diff $(DIFF_BASE)` with `--fail-on timed-out,errored,flaky`).
- **Ignore Hygiene:** Added `mutants/` to `.gitignore` and `mutants` + `.gremlins.yaml` to `.containerignore`.
- **Targeted Unit Tests (`78.06% → 97.72%` efficacy):**
  - `internal/domain/domain_test.go`: exact `math.MaxInt64` material-quantity sum boundary (`100%` domain efficacy).
  - `internal/adapter/auth/jwks_bounds_test.go`: `NewJWKSVerifier` zero/negative/1ns defaults, exact `CacheTTL` and `MinRefreshInterval` nanosecond boundaries, non-forced cache hit vs empty-key refetch, and isolated malformed JWK filter branches (`kty`, `crv`, empty `x`, short key).
  - `internal/app/{commission_mutation_test,event_sync_test,fakes_test}.go`: pagination `Limit`/`Offset` clamping, zero/mixed smith batch hydration, non-empty material overrides, exact `QuotedAmount=0` & custom `QuotedCurrency`, `AlreadyExisted` compensating-release guard, zero-material start/cancel paths, `canWorkCommission` RBAC matrix, exact `2000`/`500` rune boundaries, and `EventSyncService` idempotency/error/guard coverage.
  - `internal/config/config_boundary_test.go`: exact port (`1`/`65535`), `MaxBackoff==BaseBackoff`, `JWTLeeway=0`, `SamplerArg` (`0.0`/`1.0`), per-stream/consumer NATS checks, `parsePositiveInt` boundary, whitespace `CONFIG_FILE`, empty `SSLMode` DSN, and unredacted empty `ExplicitURL`.

### Verification & Metrics
- **Vet & Unit Tests:** `make vet` clean; `make test` (`-race`) green across all packages.
- **Coverage (`make coverage`):** **87.6%** whole-repo statements (`1740/1986`, up from `87.0%`).
- **Mutation Testing (`make mutants`):** **97.7%** efficacy (`343/351` killed, `8` equivalent survivors, `0` timeouts, `100.0%` mutator coverage) in `~19s`; `make mutants-diff` clean.
- **SOLID & LOC:** Every hand-written file (production and test) `<= 334` LOC.
- **Integration (`make test-integration`) & OCI (`make build-image`):** Both green.

---

## 2026-12-26 — Slice 10 Wave 2 Complete: Backend Hardening, Concurrency Safety, ADR 0011 Parity & ≥ 85% Coverage

### Summary of Changes
- **Lifecycle & Shutdown (H4):** Separated `bgCtx` for outbox relay and NATS pull consumers in `cmd/commissions/main.go`, draining `httpServer.Shutdown(shutCtx)` first (logging errors) before cancelling background workers; added `server.read_header_timeout: 5s` to config and `stdhttp.Server`.
- **NATS PullConsumer Reliability (`internal/adapter/nats/consumer.go`):** Switched failed `PublishDLQ` handling from `Term()` to `NakWithDelay`, added a `MaxDeliver + 3` JetStream retry cushion for transient DLQ publish failures, and updated `Run` to `cc.Drain()` on shutdown and reconnect when `cc.Closed()` fires.
- **DB Reads, `FOR UPDATE` Locking & N+1 Elimination:** Added `sqlc` queries `GetCommissionByIDForUpdate`, `GetCommissionByReservationIDForUpdate`, `ListCommissionMaterialsByCommissionIDs`, and `ListSmithProjectionsByIDs`; injected read-only repo ports into `CommissionService` (eliminating write-TX overhead on reads); batched `ListCommissions` materials and smith projections (`ANY($1::uuid[])`); switched all mutating transactions and `EventSyncService` to `FOR UPDATE`; used `context.WithoutCancel(ctx)` + `5s` timeout on compensating `ReleaseReservation`; closed patron cancel TOCTOU; added explicit reconciliation `ERROR` logs when DB commit fails after `ConsumeReservation` / `ReleaseReservation` RPCs.
- **HTTP, OTel & ADR 0011 Parity:** Logged 500s via `*Server.writeDomainError`; redacted raw errors on `/readyz`; rejected trailing JSON tokens in request decoders; mirrored `identity` OTel route cardinality (`span.SetName(pattern)`, `http.route`, `forge.request_id`); standardized config to `database.ssl_mode`, `auth.issuer`/`audience`, `PORT` (with `SERVER_PORT` fallback), `DATABASE_SSL_MODE`, redacted `Config.String()`, `LoggingConfig.SlogLevel()`, and complete `validate.go` bounds checks.
- **Low-Severity Cleanups & Coverage Tooling:** Added JWKS `refreshMu` single-flight + `io.LimitReader`; switched string bounds to `utf8.RuneCountInString` and added `int64` overflow checks; introduced sealed `domain.DomainEvent` on `OutboxWriter`/`EncodeEvent`; pruned unused `internal/gen/proto/forge/identity/v1/`; wired shared `../rivendell-forge-docs/scripts/go-cover-html` into `Makefile`.

### Verification & Metrics
- **Vet & Unit Tests:** `make vet` clean; `make test` (`-race`) green across all packages.
- **Coverage (`make coverage`):** **87.0%** whole-repo statements (`1727/1986`, up from `80.1%`, target ≥ 85.0%), generating both `coverage/index.html` + per-file source pages and updating `README.md` badge.
- **SOLID & LOC:** Max hand-written non-test `.go` file **286 LOC** (≤ 350 LOC); zero infra/OTel imports in `internal/domain/` or `internal/app/`.
- **Integration (`make test-integration`):** PASS against ephemeral `infra/compose.test.yml` (`internal/integration` `1.212s`).
- **OCI Image (`make build-image`):** `localhost/rivendell-forge-commissions:local` built cleanly.

---

## 2026-12-24 — Slice 8.1 Complete: Commissions Service Backend, Internal gRPC, Projections & Observability

### Summary of Changes
- **Scaffolding & Codegen:** Initialized Go 1.27.5 module (`go.mod`, `Makefile`, `buf.gen.yaml`, `sqlc.yaml` with `emit_interface: true`, `.containerignore`, multi-stage static Go → `gcr.io/distroless/static-debian12:nonroot` `Containerfile` baking `config/default.yaml` to `/etc/forge/default.yaml`). Generated Protobuf/gRPC stubs (`common/v1`, `identity/v1`, `smiths/v1`, `materials/v1`, `commissions/v1`) and `sqlc` queries.
- **Configuration & OpenTelemetry (`internal/config/`, `internal/observability/`):** Implemented layered YAML (`config/default.yaml` + `CONFIG_FILE` overlay → Layer-3 env vars → Layer-4 `DATABASE_PASSWORD_FILE` fail-fast) with secret redaction, plus OTel v1.48.0 OTLP/HTTP traces (`/v1/traces`) & `otelslog` logs (`/v1/logs`), `TraceLogHandler` JSONL `trace_id`/`span_id`, and silent no-op default mode.
- **Hexagonal Domain & Application (`internal/domain/`, `internal/app/`):** Pure Go state machine (`submitted` → `approved` → `in_progress` → `completed`, `materials_expired` → re-approve `v2`, `cancelled`) with zero infra/OTel/protobuf imports; locked A1 (deactivated assigned smith retained with `assigned_smith_active = false`, `/start` blocked with `409 Conflict`) and A2 (`reservation_ttl_seconds` default `0` non-expiring).
- **Adapters (`internal/adapter/`):**
  - `auth/`: Ed25519 JWKS verifier with TTL cache, rate-limited refresh-on-`InvalidSignature`, and outbound W3C trace injection.
  - `materialsgrpc/`: `google.golang.org/grpc` client with `otelgrpc.NewClientHandler()` (`v0.73.0`), forwarded `authorization` + `x-request-id` metadata, and gRPC status → domain error mapping (`CheckAvailability`, `ReserveMaterials`, `ConsumeReservation`, `ReleaseReservation`).
  - `postgres/`: Embedded `goose` migration `00001_init_commissions.sql`, `sqlc` repositories (`commissions`, `smith_projections`, `processed_events`, `outbox_events`), `UnitOfWork`, and `FOR UPDATE SKIP LOCKED` outbox relay with `PRODUCER` spans.
  - `nats/`: Split SRP codecs (`codec_encode.go`, `codec_decode.go`), `FORGE_COMMISSIONS` publisher with W3C headers, durable `DeliverAll` pull consumers for `FORGE_SMITHS` and `FORGE_MATERIALS` (`CONSUMER` `child-of` spans + `FORGE_DLQ` routing).
  - `http/`: Modular stdlib `net/http` handlers (`handlers_read.go`, `handlers_write.go`, `dto.go`, `middleware.go`, `tracing.go`) + `cmd/commissions/{main,healthcheck,daily_log}.go`.

### Verification & Metrics
- **Quality & SOLID:** `make vet` clean; `make test` (`-race`) all green; **`make coverage`: 80.1%** whole-repo statements (excluding `sqlcgen/` and `internal/gen/`); every hand-written file (production and test) **≤ 273 LOC** (max production file: `commission_lifecycle.go` 267 LOC; max test file: `handler_test.go` 273 LOC); zero forbidden infra/OTel imports in `internal/domain/` or `internal/app/`.
- **Integration (`make test-integration`):** Passed in `1.171s` Vault-free & LGTM-free against ephemeral `infra/compose.test.yml` (`postgres-test:5433`, `nats-test:4223`, in-process gRPC `MaterialsService`) covering migrations, `FORGE_SMITHS` hydration, `Approve v1 → Expired → Re-approve v2 → Start → Complete`, `Cancel → Release`, `FORGE_COMMISSIONS` outbox, and `FORGE_DLQ`.
- **Container Image (`make build-image`):** `26.4 MB` rootless distroless OCI image.
- **Full-Stack Live E2E & Observability:** Verified live against `http://localhost:8080` and Grafana LGTM (`:3000`): 7-span unified Tempo waterfalls spanning `rivendell-forge-gateway` → `rivendell-forge-commissions` (HTTP + `otelgrpc`) → `rivendell-forge-materials` (Swift `:9093` `GRPCTracingInterceptor` + outbox) → NATS JetStream → `commissions` consumer; correlated Loki OTLP logs & JSONL `trace_id`/`span_id`; zero `/healthz`/`/readyz` spans; `0400` `secrets_commissions` isolation; clean default no-op mode.

---

## 2026-12-20 — Repository Bootstrap & Slice 7 Planning Docs

- Cloned SHA-256 repository `rivendell-forge-commissions` and added initial engineering guidelines (`AGENTS.md`), architecture overview (`README.md`), `.gitignore`, and file-level implementation plan (`dev/slice-8-commissions-plan.md`) ahead of Wave 0 contract freeze.
