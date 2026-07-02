# pheromoneai Makefile
#
# Standard build targets for the four Go binaries (admin / gateway / worker /
# cronjobs). Version metadata is injected via ldflags from git + the VERSION env
# var. Run `make help` to see all targets.

SHELL := /usr/bin/env bash

# ---- Version metadata (overridable via env / CI) ---------------------------
VERSION ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)
COMMIT  ?= $(shell git rev-parse --short HEAD 2>/dev/null || echo unknown)
BUILD_TIME ?= $(shell date -u +%Y-%m-%dT%H:%M:%SZ)

VERSION_PKG := github.com/PheromoneAI/pheromoneai/pkg/version
LDFLAGS := -X $(VERSION_PKG).Version=$(VERSION) \
           -X $(VERSION_PKG).Commit=$(COMMIT) \
           -X $(VERSION_PKG).BuildTime=$(BUILD_TIME)

# ---- Tooling ---------------------------------------------------------------
GO          := go
GOLANGCI    := bin/golangci-lint
GOLANGCI_VER := v2.12.2
MIGRATE     := bin/migrate
SQLC        := bin/sqlc

# Migrate is built with the pgx5 tag so its CLI speaks the pgx5:// scheme that
# matches the project's pgx/v5 driver (see tools_migrate.go).
MIGRATE_TAGS := tools pgx5

BINARIES := admin gateway worker cronjobs

# ---- Targets ---------------------------------------------------------------
.PHONY: help
help: ## Show this help
	@awk 'BEGIN {FS = ":.*##"; printf "Usage:\n  make <target>\n\nTargets:\n"} \
	  /^[a-zA-Z_-]+:.*?##/ { printf "  \033[36m%-12s\033[0m %s\n", $$1, $$2 }' $(MAKEFILE_LIST)

.PHONY: build
build: ## Build all four binaries into bin/
	@mkdir -p bin
	@for bin in $(BINARIES); do \
	  echo "  building $$bin"; \
	  $(GO) build -ldflags "$(LDFLAGS)" -o bin/$$bin ./cmd/$$bin || exit 1; \
	done

.PHONY: test
test: ## Run all tests with race detector and coverage
	$(GO) test ./... -race -coverprofile=coverage.out -covermode=atomic

.PHONY: integration-test
integration-test: ## Run integration tests (testcontainers PG/Redis)
	$(GO) test ./... -race -tags=integration

.PHONY: lint
lint: $(GOLANGCI) ## Run golangci-lint
	$(GOLANGCI) run ./...

.PHONY: fmt
fmt: ## Format Go sources (gofmt -s + goimports)
	$(GO) fmt ./...
	gofmt -s -w $(shell find . -name '*.go' -not -path './web/*')
	@command -v goimports >/dev/null 2>&1 && goimports -w $(shell find . -name '*.go' -not -path './web/*') || echo "goimports not installed; run make tools"

.PHONY: vet
vet: ## Run go vet
	$(GO) vet ./...

.PHONY: clean
clean: ## Remove build artifacts and coverage
	rm -rf bin coverage.out coverage.html

.PHONY: tools
tools: ## Install pinned dev tools (golangci-lint, migrate, sqlc, mockgen, goimports)
	$(GO) install github.com/golangci/golangci-lint/v2/cmd/golangci-lint@$(GOLANGCI_VER)
	$(GO) install -tags "$(MIGRATE_TAGS)" github.com/golang-migrate/migrate/v4/cmd/migrate
	$(GO) install github.com/sqlc-dev/sqlc/cmd/sqlc@latest
	$(GO) install go.uber.org/mock/mockgen@v0.5.0
	$(GO) install golang.org/x/tools/cmd/goimports@latest

.PHONY: tidy
tidy: ## Tidy and verify module dependencies
	$(GO) mod tidy
	$(GO) mod verify

.PHONY: verify
verify: build lint test ## Build, lint, and test in one shot

# Install a local pinned golangci-lint into bin/ if not present.
$(GOLANGCI):
	@echo "installing pinned golangci-lint $(GOLANGCI_VER) -> bin/"
	$(GO) install github.com/golangci/golangci-lint/v2/cmd/golangci-lint@$(GOLANGCI_VER)
	@mkdir -p bin && cp $$(go env GOPATH)/bin/golangci-lint bin/golangci-lint 2>/dev/null || true

# Install a local migrate CLI (pgx5-enabled) into bin/ if not present.
$(MIGRATE):
	@echo "installing migrate (tags: $(MIGRATE_TAGS)) -> bin/"
	$(GO) install -tags "$(MIGRATE_TAGS)" github.com/golang-migrate/migrate/v4/cmd/migrate
	@mkdir -p bin && cp $$(go env GOPATH)/bin/migrate bin/migrate 2>/dev/null || true

# Install a local sqlc CLI into bin/ if not present.
$(SQLC):
	@echo "installing sqlc -> bin/"
	$(GO) install github.com/sqlc-dev/sqlc/cmd/sqlc@latest
	@mkdir -p bin && cp $$(go env GOPATH)/bin/sqlc bin/sqlc 2>/dev/null || true

# ---- Database migrations ----------------------------------------------------
#
# DATABASE_URL must be a pgx5:// URL (the migrate CLI is built with the pgx5
# tag). Example:
#   export DATABASE_URL="pgx5://pheromoneai:secret@localhost:5432/pheromoneai?sslmode=disable"
#   make migrate-up

.PHONY: migrate-up
migrate-up: $(MIGRATE) ## Apply all pending up migrations
	$(MIGRATE) -path migrations -database "$(DATABASE_URL)" up

.PHONY: migrate-down
migrate-down: $(MIGRATE) ## Roll back the most recent migration
	$(MIGRATE) -path migrations -database "$(DATABASE_URL)" down 1

.PHONY: migrate-create
migrate-create: ## Create a new migration pair: make migrate-create name=add_foo
	@test -n "$(name)" || { echo "usage: make migrate-create name=add_foo"; exit 1; }
	$(MIGRATE) create -ext sql -dir migrations -seq $(name)

.PHONY: migrate-version
migrate-version: $(MIGRATE) ## Print the current migration version
	$(MIGRATE) -path migrations -database "$(DATABASE_URL)" version

.PHONY: migrate-force
migrate-force: $(MIGRATE) ## Force the migration version: make migrate-force v=1
	@test -n "$(v)" || { echo "usage: make migrate-force v=1"; exit 1; }
	$(MIGRATE) -path migrations -database "$(DATABASE_URL)" force $(v)

# ---- SQL code generation (sqlc) --------------------------------------------
.PHONY: sqlc-generate
sqlc-generate: $(SQLC) ## Generate type-safe Go query code from SQL
	$(SQLC) generate

# ---- Web frontend (AntD Pro V6 + Umi 4) ------------------------------------
#
# 前端工程在 web/，pnpm 管理。首次需 `make web-install` 装依赖。
# 开发：make web-dev（启动 max dev，默认 :8000，代理 /api /share → admin:8080）
# 构建：make web-build（产物 web/dist/，含 sourcemap）

WEB_DIR := web

.PHONY: web-install
web-install: ## Install web frontend dependencies (pnpm)
	cd $(WEB_DIR) && pnpm install

.PHONY: web-dev
web-dev: ## Start web dev server (max dev)
	cd $(WEB_DIR) && pnpm dev

.PHONY: web-build
web-build: ## Build web frontend to web/dist/
	cd $(WEB_DIR) && pnpm build

.PHONY: web-lint
web-lint: ## Lint web frontend (eslint)
	cd $(WEB_DIR) && pnpm lint

.PHONY: web-typecheck
web-typecheck: ## Typecheck web frontend (tsc --noEmit)
	cd $(WEB_DIR) && pnpm typecheck

.PHONY: web-test
web-test: ## Run web frontend tests (vitest)
	cd $(WEB_DIR) && pnpm test

# ---- Local CI reproduction --------------------------------------------------
#
# Reproduces the GitHub Actions CI pipeline locally without `act`. Runs the
# same checks ci.yml runs on a PR:
#   1. go vet + lint (golangci-lint v2)
#   2. go test (-race + coverage)
#   3. web typecheck + lint + build + test
#   4. migration reversibility (up -> down -> up against an ephemeral PG via
#      docker compose, mirroring the migration-test job)
#
# Requires: Go, pnpm, and Docker (for the PG migration check). The go-security
# job (gosec/govulncheck) and image builds are not run here — golangci-lint
# embeds gosec (run via `make lint`), and images build with `docker build -f
# Dockerfile.<service>`.
CI_LOCAL_DB_URL := pgx5://pheromoneai:pheromoneai@localhost:5432/pheromoneai?sslmode=disable

.PHONY: ci-local
ci-local: ## Reproduce the CI pipeline locally (lint + test + web + migration check)
	@echo "==> [1/4] Go vet + lint"
	$(GO) vet ./...
	$(MAKE) lint
	@echo "==> [2/4] Go test (race + coverage)"
	$(MAKE) test
	@echo "==> [3/4] Web typecheck + lint + build + test"
	cd $(WEB_DIR) && pnpm install --frozen-lockfile
	cd $(WEB_DIR) && pnpm typecheck && pnpm lint && pnpm build && pnpm test
	@echo "==> [4/4] Migration reversibility (docker compose PG up -> down -> up)"
	@command -v docker >/dev/null 2>&1 || { echo "docker not found; skipping migration check"; exit 0; }
	docker compose up -d postgres
	@trap 'docker compose stop postgres >/dev/null 2>&1 || true' EXIT; \
	  for i in 1 2 3 4 5 6 7 8 9 10; do \
	    docker compose exec -T postgres pg_isready -U pheromoneai -d pheromoneai >/dev/null 2>&1 && break; \
	    echo "  waiting for postgres..."; sleep 2; \
	  done; \
	  DATABASE_URL="$(CI_LOCAL_DB_URL)" $(MAKE) migrate-up; \
	  DATABASE_URL="$(CI_LOCAL_DB_URL)" $(MIGRATE) -path migrations -database "$(CI_LOCAL_DB_URL)" down 1; \
	  DATABASE_URL="$(CI_LOCAL_DB_URL)" $(MAKE) migrate-up
	@echo "==> ci-local: all checks passed"
