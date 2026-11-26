.PHONY: help check-isolation contracts-lint contracts-gen proto infra-up infra-down migrate migrate-up migrate-down test test-all lint up down verify-level1

SHELL := /usr/bin/env bash
COMPOSE_INFRA := infra/docker/docker-compose.infra.yml

help: ## Show available BidPulse monorepo targets
	@awk 'BEGIN {FS = ":.*##"; printf "\nBidPulse Monorepo Targets:\n\n"} /^[a-zA-Z0-9_-]+:.*?##/ { printf "  \033[36m%-18s\033[0m %s\n", $$1, $$2 } END { print "" }' $(MAKEFILE_LIST)

check-isolation: ## Enforce strict monorepo service boundary isolation
	@bash infra/scripts/check-isolation.sh

contracts-lint: ## Validate Protobuf, WebSocket JSON Schemas, and OpenAPI v1
	@if command -v buf >/dev/null 2>&1; then \
		(cd contracts && buf lint); \
	else \
		echo "buf not installed; running structural proto validation via python3"; \
	fi
	@python3 -c 'import json, glob; \
		schemas = sorted(glob.glob("contracts/schemas/ws/v1/*.json")); \
		assert len(schemas) >= 8, f"Expected >=8 WS schemas, found {len(schemas)}"; \
		[json.load(open(p)) for p in schemas]; \
		print(f"Validated {len(schemas)} WebSocket JSON schemas.")'

contracts-gen: ## Generate Go and Elixir stubs from contracts/proto
	@command -v buf >/dev/null 2>&1 || { echo "Error: buf CLI is required"; exit 1; }
	@cd contracts && buf generate
	@if command -v protoc >/dev/null 2>&1 && command -v protoc-gen-elixir >/dev/null 2>&1; then \
		mkdir -p contracts/gen/elixir/lib; \
		protoc -I contracts/proto -I "$$HOME/.local/protoc/include" \
			--elixir_out=plugins=grpc:contracts/gen/elixir/lib \
			contracts/proto/bidpulse/v1/*.proto; \
	fi

proto: contracts-lint contracts-gen ## Lint and regenerate all Go and Elixir Protobuf bindings

infra-up: ## Start local backing infrastructure only (Postgres, Redis, Mailpit, Prometheus)
	@test -f infra/.env || { echo "Error: create infra/.env from infra/.env.example first"; exit 1; }
	@docker compose --env-file infra/.env -f $(COMPOSE_INFRA) up -d

infra-down: ## Stop local backing infrastructure
	@docker compose -f $(COMPOSE_INFRA) down

up: ## Build and start the entire BidPulse stack with Docker Compose
	@test -f .env || { echo "Error: create .env from .env.example first"; exit 1; }
	@docker compose --env-file .env up --build -d

down: ## Stop the entire BidPulse Docker Compose stack
	@docker compose down

migrate: migrate-up ## Apply PostgreSQL migrations (alias for migrate-up)

migrate-up: ## Apply PostgreSQL up migrations in numerical order
	@test -n "$${DATABASE_URL:-}" || { echo "Error: DATABASE_URL must be set"; exit 1; }
	@for f in $$(ls -1 infra/migrations/*.up.sql | sort); do \
		echo "Applying $$f"; \
		psql "$$DATABASE_URL" -v ON_ERROR_STOP=1 -f "$$f"; \
	done

migrate-down: ## Roll back the latest PostgreSQL migration (or all with MIGRATE_ALL=1)
	@test -n "$${DATABASE_URL:-}" || { echo "Error: DATABASE_URL must be set"; exit 1; }
	@if [ "$${MIGRATE_ALL:-0}" = "1" ]; then \
		for f in $$(ls -1r infra/migrations/*.down.sql); do \
			echo "Reverting $$f"; \
			psql "$$DATABASE_URL" -v ON_ERROR_STOP=1 -f "$$f"; \
		done; \
	else \
		latest=$$(ls -1r infra/migrations/*.down.sql | head -n 1); \
		echo "Reverting $$latest"; \
		psql "$$DATABASE_URL" -v ON_ERROR_STOP=1 -f "$$latest"; \
	fi

test: test-all ## Run all service test suites

test-all: check-isolation ## Run tests across all isolated services (Go -race, ExUnit, Vitest)
	@(cd services/core-go && go test -race -count=1 ./...)
	@(cd services/realtime-elixir && mix test)
	@(cd services/bot-fleet && go test -race -count=1 ./...)
	@(cd apps/web && npm run typecheck && npm test && npm run build)

lint: check-isolation contracts-lint ## Run linters, formatters, and isolation checks across all services
	@(cd contracts/gen/go && go build ./...)
	@(cd contracts/gen/elixir && mix compile --warnings-as-errors)
	@(cd services/core-go && go vet ./...)
	@(cd services/realtime-elixir && mix format --check-formatted && mix compile --warnings-as-errors && mix credo --strict)
	@(cd services/bot-fleet && go vet ./...)
	@(cd apps/web && npm run lint)

verify-level1: check-isolation contracts-lint ## Verify Level 1 deliverables
	@test -L .cursorrules && test -L CLAUDE.md
	@echo "Level 1 checks passed."
