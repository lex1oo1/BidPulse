# BidPulse — Real-Time Polyglot Auction Platform

BidPulse is a production-ready, real-time English auction platform built as a strictly isolated polyglot microservices monorepo (**Go + Elixir/OTP + Next.js/TypeScript**).

---

## Architecture Overview

| Service / Directory | Stack | Responsibility | Local Port |
| :--- | :--- | :--- | :--- |
| [`services/core-go/`](services/core-go/AGENTS.md) | Go (`pgx/v5`, gRPC, REST) | Authoritative source of truth: auth/sessions, wallets & double-entry escrow ledger, atomic `SELECT ... FOR UPDATE` bidding, anti-sniping, transactional outbox + SMTP/Webhook relay, and audit logs | `127.0.0.1:8080` (REST), `:50051` (gRPC), `:9100` (metrics) |
| [`services/realtime-elixir/`](services/realtime-elixir/AGENTS.md) | Elixir / Phoenix + OTP | Real-time WebSocket gateway (`auction:<id>`, `lobby:auctions`, `user:<id>`), `DynamicSupervisor` + `AuctionServer` `GenServer`s with crash recovery, countdown timers, Phoenix Presence, and Redis PubSub bridge | `127.0.0.1:4000` |
| [`services/bot-fleet/`](services/bot-fleet/AGENTS.md) | Go (HTTP + WebSocket) | Isolated Demo Mode & load simulator acting strictly as external public clients (`Aggressive`, `Sniper`, and `Conservative` strategies) | `127.0.0.1:8090` (control), `:9102` (metrics) |
| [`apps/web/`](apps/web/AGENTS.md) | Next.js 15 / React 19 / TS | Same-origin BFF proxy, live Auction Lobby & Room UI, Notification Center + toasts, Wallet ledger, and RBAC Admin & Demo Control Panel | `127.0.0.1:3000` |
| [`contracts/`](contracts/AGENTS.md) | Buf Protobuf, JSON Schema, OpenAPI 3.1 | Single source of truth for gRPC, WebSocket payloads, and REST schemas + generated Go/Elixir bindings | — |
| [`infra/`](infra/) | PostgreSQL 16, Redis 7, Mailpit, Prometheus | SQL migrations (`000001`–`000006`), isolation guard, and observability config | `:5432`, `:6379`, `:8025` (Mailpit UI), `:9090` (Prometheus) |
| [`docs/`](docs/architecture.md) | Markdown + Mermaid | System architecture, sequence diagrams, data model, and ADRs | — |

### Service Isolation Guarantees
- Zero cross-service internal imports — shared types live exclusively in `contracts/`.
- Only `services/core-go` connects to PostgreSQL (using least-privilege role `bidpulse_app`).
- Automated enforcement runs via `make check-isolation` (`infra/scripts/check-isolation.sh`).

---

## Quickstart (Full Stack)

```bash
cp .env.example .env
# Populate strong random secrets in .env (PostgreSQL, Redis, SESSION_HASH_PEPPER,
# WEBHOOK_ENCRYPTION_KEY, SECRET_KEY_BASE, BOT_FLEET_TOKEN, DEMO_ADMIN_PASSWORD)

make up
```

Once healthy:
- **Web UI & Admin Panel:** `http://127.0.0.1:3000`
- **Core REST API (`/healthz`, `/readyz`):** `http://127.0.0.1:8080`
- **Realtime WebSocket Gateway (`/healthz`, `/readyz`):** `http://127.0.0.1:4000`
- **Mailpit Email Inspector:** `http://127.0.0.1:8025`
- **Prometheus:** `http://127.0.0.1:9090`

Stop everything cleanly with `make down`.

---

## Development, Testing & Verification

```bash
make proto            # Lint & regenerate Go + Elixir Protobuf/gRPC stubs
make lint             # Isolation check, buf/schema lint, go vet, mix format/credo, eslint
make test-all         # Run Go -race suites, ExUnit, Vitest, typecheck, and Next.js build
make migrate          # Apply PostgreSQL migrations against $DATABASE_URL
```

---

## AI & Human Contributor Onboarding

1. **Always read [AGENTS.md](AGENTS.md)** (mirrored to `.cursorrules` and `CLAUDE.md`) and the target service's local `AGENTS.md` before modifying any file.
2. Follow **GitFlow**: branch `feature/<scope>-<name>` off `develop`, make atomic Conventional Commits, run `make lint` and `make test-all`, and merge via `--no-ff` back into `develop` (never commit directly to `main`).
3. Follow **Contract-First**: edit `contracts/` and run `make proto` before changing service code.
