# PEART build and check targets.
# `make check` is what CI runs. Run it before opening a PR.

SHELL := /bin/bash
.DEFAULT_GOAL := help

GO       ?= go
BIN      := bin
VERSION  ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)
LDFLAGS  := -X main.version=$(VERSION)
DB       ?= ./data/peart.db

.PHONY: help
help: ## Show this help
	@grep -E '^[a-zA-Z_-]+:.*?## ' $(MAKEFILE_LIST) \
		| awk 'BEGIN {FS = ":.*?## "}; {printf "  \033[36m%-16s\033[0m %s\n", $$1, $$2}'

# ----------------------------------------------------------------- build

.PHONY: build
build: ## Build both binaries with -trimpath
	@mkdir -p $(BIN)
	$(GO) build -trimpath -ldflags '$(LDFLAGS)' -o $(BIN)/peart        ./cmd/peart
	$(GO) build -trimpath -ldflags '$(LDFLAGS)' -o $(BIN)/peart-portal ./cmd/peart-portal

.PHONY: clean
clean: ## Remove build output
	rm -rf $(BIN) coverage.out sbom.json

# ----------------------------------------------------------------- checks

.PHONY: check
check: fmt-check vet lint vuln spec test ## Everything CI runs

.PHONY: fmt
fmt: ## Format the code
	gofmt -w .
	goimports -w .

.PHONY: fmt-check
fmt-check: ## Fail if the code is not formatted
	@out=$$(gofmt -l .); \
	if [ -n "$$out" ]; then echo "not gofmt'd:"; echo "$$out"; exit 1; fi

.PHONY: vet
vet: ## go vet
	$(GO) vet ./...

.PHONY: lint
lint: ## golangci-lint
	golangci-lint run

.PHONY: vuln
vuln: ## Known vulnerabilities in dependencies. Blocks the merge.
	govulncheck ./...

.PHONY: test
test: ## Unit and integration tests
	$(GO) test -race -coverprofile=coverage.out ./...

.PHONY: test-payloads
test-payloads: ## Only the hostile content corpus, across every output context
	$(GO) test -race -run 'TestPayload' ./...

.PHONY: spec
spec: ## Validate the OpenAPI contracts and diff them against the registered routes
	openapi-spec-validator api/openapi.yaml
	openapi-spec-validator api/openapi-portal.yaml
	# cmd/peart has no spec-diff subcommand yet: task 0.1 only adds `version`. The route-vs-
	# contract check lands in task 5.11, together with the CI step that will call it. Until then
	# this step only validates the two documents in isolation.
	@echo "spec-diff: skipped, cmd/peart spec-diff does not exist yet (task 5.11)"

.PHONY: sbom
sbom: ## Generate the SBOM published with each release
	cyclonedx-gomod mod -json -output sbom.json

# ----------------------------------------------------------------- run

.PHONY: migrate
migrate: ## Apply migrations to the local database
	$(GO) run ./cmd/peart migrate --db $(DB)

.PHONY: seed
seed: ## Populate a complete fictional engagement for evaluation and screenshots
	$(GO) run ./cmd/peart seed --db $(DB)

.PHONY: run
run: ## Start the internal surface
	$(GO) run ./cmd/peart serve --db $(DB)

.PHONY: run-portal
run-portal: ## Start the client portal
	$(GO) run ./cmd/peart-portal serve --db $(DB)

# ----------------------------------------------------------------- ops

.PHONY: backup
backup: ## Consistent encrypted backup. Never copies the live database file.
	$(GO) run ./cmd/peart backup --db $(DB) --out ./backups

.PHONY: backup-roundtrip
backup-roundtrip: ## Backup then restore into a temporary directory. Untested backup is no backup.
	$(GO) run ./cmd/peart backup-roundtrip --db $(DB)

.PHONY: fsck
fsck: ## Report missing evidence files, hash mismatches and derived state divergence
	$(GO) run ./cmd/peart fsck --db $(DB)
