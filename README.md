# `rivendell-forge-commissions` (Go — Slice 8.1)

![Go 1.27](https://img.shields.io/badge/Go-1.27-00ADD8?logo=go&logoColor=white) ![Coverage](https://img.shields.io/badge/coverage-87.6%25-brightgreen) ![Mutation](https://img.shields.io/badge/mutation-97.7%25-brightgreen) ![Interface](https://img.shields.io/badge/interface-REST%20%C2%B7%20gRPC%20%C2%B7%20NATS%20%C2%B7%20OTel-6E56CF) ![License](https://img.shields.io/badge/license-MIT-blue)

Patron commission intake, staff review/quoting, atomic scarce-material reservation orchestration (internal gRPC → `materials`), local smith read-model coordination (`FORGE_SMITHS`), and commission lifecycle tracking for **The Forge of Rivendell**.

- **Specification:** [Spec 008](https://github.com/rojoherrero/rivendell-forge-docs/blob/main/specs/008-commissions-service.md)
- **OpenAPI Contract:** [commissions-v1.yaml](https://github.com/rojoherrero/rivendell-forge-docs/blob/main/openapi/commissions-v1.yaml)
- **Bruno Collection:** [bruno/commissions-v1](https://github.com/rojoherrero/rivendell-forge-docs/blob/main/bruno/README.md)
- **Protobuf Contracts:**
  - Emitted: [forge/commissions/v1/events.proto](https://github.com/rojoherrero/rivendell-forge-docs/blob/main/proto/forge/commissions/v1/events.proto)
  - gRPC Client: [forge/materials/v1/service.proto](https://github.com/rojoherrero/rivendell-forge-docs/blob/main/proto/forge/materials/v1/service.proto)
  - Consumed: [forge/smiths/v1/events.proto](https://github.com/rojoherrero/rivendell-forge-docs/blob/main/proto/forge/smiths/v1/events.proto), [forge/materials/v1/events.proto](https://github.com/rojoherrero/rivendell-forge-docs/blob/main/proto/forge/materials/v1/events.proto)
- **Architecture:** Pragmatic Hexagonal Architecture + `UnitOfWork` ([ADR 0005](https://github.com/rojoherrero/rivendell-forge-docs/blob/main/adr/0005-service-internal-architecture.md), [ADR 0006](https://github.com/rojoherrero/rivendell-forge-docs/blob/main/adr/0006-go-service-stack-and-testing.md), [ADR 0008](https://github.com/rojoherrero/rivendell-forge-docs/blob/main/adr/0008-internal-grpc-boundary.md), [ADR 0011](https://github.com/rojoherrero/rivendell-forge-docs/blob/main/adr/0011-config-and-secrets-vault.md), [ADR 0012](https://github.com/rojoherrero/rivendell-forge-docs/blob/main/adr/0012-opentelemetry-and-distributed-observability.md))

## Microservice Flow

```mermaid
flowchart LR
    GW["Rust Edge Gateway (:8080)<br/>/v1/commissions*"] -->|"REST/JSON + Bearer JWT + traceparent"| HTTP["HTTP Adapter (net/http + OTel + slog :8084)"]
    HTTP -. "Verify JWT (cached Ed25519 JWKS)" .-> ID["identity (:8081)"]
    HTTP --> App["App: CommissionService & Lifecycle"]
    App --> Domain["Domain Core (State Machine, Invariants, Events)"]

    App -->|"Check / Reserve / Consume / Release"| GRPC["Materials gRPC Client (otelgrpc)"]
    GRPC -->|"Internal gRPC (:9093) + Bearer JWT + traceparent"| MAT["materials (Swift :9093)"]

    App -->|"WithinTx"| UoW["UnitOfWork Port (pgx.Tx)"]
    UoW --> PG["Postgres Adapter (pgx/v5 + sqlc + goose)"]
    PG --> DB[("PostgreSQL (schema: commissions)")]

    PG -->|"Outbox Relay (PRODUCER span)"| NATS["NATS JetStream<br/>Stream: FORGE_COMMISSIONS"]
    NATS -- "FORGE_SMITHS (DeliverAll) & FORGE_MATERIALS (expired)<br/>(CONSUMER span + processed_events)" --> Sync["App: Event Sync Handlers"]
    Sync --> UoW
```

## Local Development Commands

1. Start shared infra (OpenBao, Postgres, NATS, Identity, Smiths, Materials) from `rivendell-forge-docs/infra/`:
   ```bash
   cd ../rivendell-forge-docs/infra
   ./up.sh                   # default no-op observability
   ./up.sh --observability   # with persistent Grafana LGTM (Tempo + Loki on :3000)
   ```
2. Run `commissions` locally on the host against local shared dependencies:
   ```bash
   ../rivendell-forge-docs/infra/up.sh --deps-only
   make run-local            # runs ./cmd/commissions on :8084 using config/default.yaml
   ```
   Defaults in `config/default.yaml` target local Postgres (`localhost:5432`), NATS (`nats://localhost:4222`), `identity` JWKS (`http://localhost:8081/.well-known/jwks.json`), and `materials` gRPC (`localhost:9093`). Override `LOCAL_DATABASE_PASSWORD` if needed (defaults to `commissions_dev_pass`).
3. Run checks and tests natively:
   ```bash
   make vet               # Go static analysis (go vet)
   make test              # Fast unit tests with race detector (in-memory fakes)
   make coverage          # Filtered Go statement coverage (coverage/index.html & coverage/coverage.out)
   make mutants           # Scoped gremlins mutation testing (>= 85% efficacy gate, updates README badge)
   make mutants-diff      # Run gremlins only on scoped files changed since DIFF_BASE (default: origin/main)
   make test-integration  # Vault-free & LGTM-free integration tests against ephemeral compose.test.yml
   ```
4. Regenerate contracts / SQL:
   ```bash
   make gen-proto
   make gen-sqlc
   ```
5. Build the slim non-root OCI container:
   ```bash
   make build-image
   ```
