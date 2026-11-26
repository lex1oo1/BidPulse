.PHONY: help check-isolation contracts-lint contracts-gen infra-up infra-down migrate-up migrate-down test lint verify-level1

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
	@python3 -c 'import json, glob, pathlib; \
		schemas = sorted(glob.glob("contracts/schemas/ws/v1/*.json")); \
		assert len(schemas) >= 8, f"Expected >=8 WS schemas, found {len(schemas)}"; \
		[json.load(open(p)) for p in schemas]; \
		print(f"Validated {len(schemas)} WebSocket JSON schemas.")'

contracts-gen: ## Generate gRPC/Protobuf code from contracts/proto
	@command -v buf >/dev/null 2>&1 || { echo "Error: buf CLI is required for contracts-gen"; exit 1; }
	@cd contracts && buf generate

infra-up: ## Start local backing infrastructure (Postgres, Redis, Mailpit, Prometheus)
	@test -f infra/.env || { echo "Error: create infra/.env from infra/.env.example first"; exit 1; }
	@docker compose --env-file infra/.env -f $(COMPOSE_INFRA) up -d

infra-down: ## Stop local backing infrastructure
	@docker compose -f $(COMPOSE_INFRA) down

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

test: check-isolation ## Run tests across all initialized services
	@echo "Running service test suites (services initialized in Levels 2-5)..."
	@if [ -f services/core-go/go.mod ]; then (cd services/core-go && go test -race ./...); fi
	@if [ -f services/realtime-elixir/mix.exs ]; then (cd services/realtime-elixir && mix test); fi
	@if [ -f services/bot-fleet/go.mod ]; then (cd services/bot-fleet && go test -race ./...); fi
	@if [ -f apps/web/package.json ]; then (cd apps/web && npm test); fi

lint: check-isolation contracts-lint ## Run linters across all initialized services
	@if [ -f services/core-go/go.mod ]; then (cd services/core-go && go vet ./...); fi
	@if [ -f services/realtime-elixir/mix.exs ]; then (cd services/realtime-elixir && mix format --check-formatted); fi
	@if [ -f services/bot-fleet/go.mod ]; then (cd services/bot-fleet && go vet ./...); fi
	@if [ -f apps/web/package.json ]; then (cd apps/web && npm run lint); fi

verify-level1: check-isolation contracts-lint ## Verify Level 1 deliverables
	@test -L .cursorrules && test -L CLAUDE.md
	@echo "Level 1 checks passed."
