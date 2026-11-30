# `services/bot-fleet/` — Agent Governance & Service Architecture

## Role & Ownership
`services/bot-fleet` is an **isolated load-testing and Demo Mode bot orchestrator** written in Go. Every simulated bot behaves strictly like an external end-user connecting over public HTTP and Phoenix WebSocket APIs.

### Package Structure
- `cmd/bot-fleet/main.go` — Entrypoint supporting Admin control-plane triggers and CLI startup flags (`-auto-start`, `-auctions`, `-bots`, `-pace`) with graceful `SIGINT`/`SIGTERM` shutdown.
- `internal/config/` — Environment loader (fails closed in `production` if `BOT_FLEET_TOKEN`, `DEMO_ADMIN_EMAIL`, or `DEMO_ADMIN_PASSWORD` are unset).
- `internal/observability/` — Structured `log/slog` JSON logger and Prometheus registry (`bidpulse_bots_active`, `bidpulse_bot_bids_sent_total`, `bidpulse_bot_ws_reconnects_total`).
- `internal/client/` — Public HTTP `RESTClient` (`__Host-bidpulse_session` cookie + `X-CSRF-Token` + `Idempotency-Key`) and `PhoenixClient` v2 WebSocket client (`?vsn=2.0.0&ws_ticket=<ticket>`, 25s heartbeats, clean close).
- `internal/strategy/` — `Aggressive`, `Sniper`, and `Conservative` bidding strategies with budget caps and pace controls (`slow`, `normal`, `intense`).
- `internal/orchestrator/` — Seeds `N` diverse auctions, registers/funds `M` bots over public REST, spawns `M` concurrent WebSocket goroutines reacting in real time, and halts cleanly on `Stop()`.
- `internal/server/` — Constant-time Bearer-authenticated control API (`/internal/demo/start`, `/internal/demo/stop`, `/internal/demo/status`), `/healthz`, `/readyz`, and `/metrics`.

## Service Invariants
- **External Client Parity:** Bots MUST authenticate via public HTTP REST, exchange single-use WS tickets, join Phoenix Channels (`auction:<id>`, `user:<bot_id>`), and submit bids with fresh UUIDv4 `idempotency_key`s.
- **Bounded Concurrency:** `auction_count` (1–20) and `bot_count` (1–100) are bounded; `Stop()` closes every WebSocket and awaits `sync.WaitGroup` completion.

## Build, Lint & Test Commands
- **Build:** `cd services/bot-fleet && go build ./cmd/bot-fleet`
- **Vet:** `cd services/bot-fleet && go vet ./...`
- **Race Tests:** `cd services/bot-fleet && go test -race -v -count=1 ./...`
- **Docker Build (repo root context):** `docker build -f services/bot-fleet/Dockerfile -t bidpulse/bot-fleet:local .`

## Forbidden Boundaries
- **DO NOT** import ANY package from `services/core-go`.
- **DO NOT** connect to PostgreSQL, Redis, or `core-go` gRPC directly.
- **DO NOT** hardcode bot passwords or control-plane tokens in source code.
