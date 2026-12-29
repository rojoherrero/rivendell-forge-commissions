PROTO_SRC := ../rivendell-forge-docs/proto
BADGE_SCRIPT := ../rivendell-forge-docs/scripts/update-coverage-badge.sh
MUTATION_BADGE_SCRIPT := ../rivendell-forge-docs/scripts/update-mutation-badge.sh
GO_COVER_HTML := ../rivendell-forge-docs/scripts/go-cover-html
TEST_INFRA := ../rivendell-forge-docs/infra/run-with-test-infra.sh
GREMLINS := $(shell command -v gremlins 2>/dev/null || echo "$(shell go env GOPATH)/bin/gremlins")
MUTATION_PKGS := ./internal/domain/... ./internal/app/... ./internal/adapter/auth/... ./internal/config/...
MUTATION_MIN_SCORE ?= 85
DIFF_BASE ?= origin/main
TEST_DATABASE_URL ?= postgres://commissions_user:commissions_dev_pass@127.0.0.1:5433/rivendell_forge?sslmode=disable
TEST_NATS_URL ?= nats://127.0.0.1:4223
LOCAL_DATABASE_PASSWORD ?= commissions_dev_pass

.PHONY: gen-proto gen-sqlc vet test test-integration coverage mutants mutants-diff build-image run-local

gen-proto:
	podman run --rm --network=host \
		-v "$(CURDIR):/service:Z" \
		-v "$(abspath $(PROTO_SRC)):/proto:ro,Z" \
		-w /service \
		docker.io/bufbuild/buf:latest generate /proto

gen-sqlc:
	podman run --rm \
		-v "$(CURDIR):/service:Z" \
		-w /service \
		docker.io/sqlc/sqlc:latest generate

vet:
	go vet ./...

test:
	go test -race ./...

test-integration:
	DATABASE_URL="$(TEST_DATABASE_URL)" NATS_URL="$(TEST_NATS_URL)" $(TEST_INFRA) go test -race -count=1 -tags=integration ./...

coverage:
	@mkdir -p coverage
	go test -race -coverpkg=./internal/...,./cmd/... -coverprofile=coverage/raw.out ./...
	@awk 'NR == 1 || ($$0 !~ /\/sqlcgen\// && $$0 !~ /\/internal\/gen\//)' coverage/raw.out > coverage/coverage.out
	@rm -f coverage/raw.out
	@go tool cover -func=coverage/coverage.out
	@test -d $(GO_COVER_HTML) && go -C $(GO_COVER_HTML) run . -in "$(CURDIR)/coverage/coverage.out" -out "$(CURDIR)/coverage" -root "$(CURDIR)" || go tool cover -html=coverage/coverage.out -o coverage/index.html
	@test -x $(BADGE_SCRIPT) && $(BADGE_SCRIPT) README.md --from-go coverage/coverage.out || true
	@echo ""
	@echo "Coverage reports written to coverage/index.html and coverage/coverage.out"

mutants:
	@test -x "$(GREMLINS)" || { echo "gremlins not found. Install: go install github.com/go-gremlins/gremlins/cmd/gremlins@v0.10.2" >&2; exit 1; }
	@mkdir -p mutants
	"$(GREMLINS)" unleash $(MUTATION_PKGS)
	$(MUTATION_BADGE_SCRIPT) README.md --from-gremlins mutants/gremlins-report.json --min-score $(MUTATION_MIN_SCORE)
	@echo "Mutation report: mutants/gremlins-report.json"

mutants-diff:
	@test -x "$(GREMLINS)" || { echo "gremlins not found. Install: go install github.com/go-gremlins/gremlins/cmd/gremlins@v0.10.2" >&2; exit 1; }
	@rc=0; "$(GREMLINS)" unleash --diff $(DIFF_BASE) --fail-on timed-out,errored,flaky $(MUTATION_PKGS) || rc=$$?; \
	if [ "$$rc" -eq 20 ]; then \
		echo "No scoped Go files changed relative to $(DIFF_BASE); skipping mutants-diff."; \
		exit 0; \
	fi; \
	exit "$$rc"

build-image:
	podman build --network=host -t rivendell-forge-commissions:local -f Containerfile .

run-local:
	DATABASE_PASSWORD="$(LOCAL_DATABASE_PASSWORD)" go run ./cmd/commissions
