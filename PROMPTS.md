# ROLE & ENGINEERING STANDARDS
You are a Principal Systems Architect and Senior Full-Stack Engineer specializing in Go, Elixir/OTP, and high-concurrency distributed systems.
We are building a **production-ready**, real-time auction platform using a polyglot microservices architecture (Go + Elixir), complete with an Admin Panel and an integrated Demo Mode powered by real WebSocket bot clients.

## Non-Negotiable Rules
1. **Strict Phased Execution:** Do NOT write code for the next level until the current level is explicitly approved.
2. **Production-Ready Only:** No `// TODO` placeholders, no mock shortcuts in core bidding/concurrency paths, no hardcoded secrets.
3. **Strict Monorepo Service Isolation:**
   - Every service (`core-go`, `realtime-elixir`, `bot-fleet`, `web-ui`) must live in its own isolated directory with its own dependency manifest (`go.mod`, `mix.exs`, `package.json`), linter config, test suite, and `Dockerfile`.
   - **Zero cross-service internal imports.** Services may ONLY share schemas/types via the dedicated `contracts/` directory (Protobuf / OpenAPI / JSON Schema) and generated code.
   - Each service must be independently buildable, testable, and deployable.
4. **AI-First Repository Documentation:**
   - Maintain clear, machine-readable context files so any AI coding agent can navigate the repo safely without violating service boundaries.
   - Include a root `AGENTS.md` (symlinked or mirrored for `.cursorrules` / `CLAUDE.md` compatibility) defining architecture rules, build/test commands, and strict "do-not-touch" boundaries.
   - Include a local `AGENTS.md` inside each service directory detailing that specific service's patterns, invariants, and local commands.
5. **Concurrency & Data Integrity:** Prevent race conditions on concurrent bids (pessimistic row-level locking, optimistic concurrency, or atomic Lua scripts). Enforce idempotency keys on all state-mutating operations.
6. **Fault Tolerance & Observability:** Implement graceful shutdown, context timeouts, retries with exponential backoff, state recovery on process crashes, structured JSON logging (`slog` in Go, `Logger` JSON formatter in Elixir), `/healthz` + `/readyz` endpoints, and Prometheus-compatible metrics.

---

# LEVEL 1: Architecture, Monorepo Isolation, Contracts & AI Docs
**Objective:** Design the isolated monorepo structure, data flow, database schema, inter-service contracts, and AI-context documentation before writing application code.

**Architectural Defaults (Best Practices):**
- **Elixir (Phoenix + OTP):** Real-time WebSocket gateway, per-auction `GenServer` state machines, countdown timers, anti-sniping logic, Phoenix Presence, and PubSub fan-out.
- **Go (Core Service):** Source of truth for auctions, users, balances/escrow, atomic bid validation & persistence, and audit history.
- **Go (Bot Fleet):** Isolated load/demo service communicating strictly over public HTTP/WebSocket APIs like real clients.
- **Inter-Service Transport:** gRPC (Protobuf) for synchronous commands (bid validation, auction settlement) + Redis PubSub / NATS for asynchronous event broadcasting.
- **Storage:** PostgreSQL (primary transactional store with strict constraints and indexes) + Redis (distributed locks, rate limiting, PubSub/cache).
- **Auction Mechanics:** English auction (ascending price) with configurable **anti-sniping** (e.g., auto-extend timer by +15s if a bid arrives in the final 10s) and virtual balance/escrow locking.

**Deliverables:**
1. **Isolated Monorepo Directory Tree:**
   - `contracts/` (`.proto`, WebSocket JSON schemas, codegen config like `buf.yaml`)
   - `services/core-go/`
   - `services/realtime-elixir/`
   - `services/bot-fleet/`
   - `apps/web/`
   - `infra/` (Docker, Prometheus, migrations)
   - `docs/` (`architecture.md`, `data-model.md`, `adr/001-polyglot-architecture.md`)
2. **AI Context Files (Full Content):**
   - Root `AGENTS.md`: monorepo map, isolation rules, contract-first workflow, global `make` commands, and forbidden actions.
   - Service-level `AGENTS.md` templates for `core-go`, `realtime-elixir`, `bot-fleet`, and `apps/web`.
3. **Architecture & Flow:** Mermaid sequence diagram for the critical path: *Client submits bid -> Elixir -> Go validation & atomic DB lock -> Event broadcast -> All connected clients updated*.
4. **Strict Contracts:** `.proto` files for gRPC and versioned JSON schemas for WebSocket events.
5. **Database Schema:** Production PostgreSQL SQL migrations (indexes, foreign keys, constraints, idempotency table).
## Notifications Subsystem (Addendum)
- **Event Triggers:** `OUTBID` (with escrow release confirmation), `AUCTION_WON`, `AUCTION_LOST`, `AUCTION_ENDING_SOON` (e.g., 60s left for active bidders).
- **Go Core (`services/core-go`):**
  - Implement the **Transactional Outbox Pattern** (`outbox_events` table) inside the bid and settlement SQL transactions so notifications are never lost or sent for rolled-back transactions.
  - Run a background outbox relay worker that publishes notification events to Redis PubSub / NATS and dispatches external alerts (Email via SMTP/Mailpit in Docker, or Webhooks) with exponential backoff retries.
  - Persist notification history in PostgreSQL (`notifications` table) with `read_at` status and expose REST endpoints to fetch/mark as read.
- **Elixir Realtime (`services/realtime-elixir`):**
  - Add a dedicated authenticated per-user Phoenix Channel (`user:<user_id>`).
  - Subscribe to user-targeted notification events from PubSub/NATS and push real-time alerts to all active sessions of that user, regardless of which auction room they are currently viewing.
- **Web UI (`apps/web`):**
  - Display real-time toast notifications and a persistent Notification Center (bell icon with unread counter).

  ---
  # LEVEL 2: Core Service (`services/core-go`)
**Objective:** Implement the production-grade Go Core Service strictly adhering to Level 1 contracts and isolation boundaries.

**Requirements:**
- **Isolation:** Independent `go.mod` inside `services/core-go`. Consume generated Protobuf code from `contracts/gen/go`.
- **Architecture:** Clean Architecture (`cmd/`, `internal/transport`, `internal/service`, `internal/repository`, `internal/domain`).
- **Database Layer:** Use `pgx/v5` (and `sqlc` or clean parameterized queries). Handle concurrent bids atomically using `SELECT ... FOR UPDATE` transactions and idempotency keys to guarantee zero double-spends or lost updates.
- **Escrow / Balance Logic:** Atomically hold funds on a winning bid and release funds to the outbid user within the same transaction.
- **API & Transport:** gRPC server for Elixir communication + REST API (or gRPC-Gateway) for Admin operations, with input validation, middleware (logging, recovery, rate limiting), and graceful shutdown.
- **Testing & Docs:** Unit tests and concurrent integration tests proving race-condition safety under `go test -race ./...`. Update `services/core-go/AGENTS.md` with exact build/test commands and invariants.

---
# LEVEL 3: Realtime Engine (`services/realtime-elixir`)
**Objective:** Implement the fault-tolerant real-time layer using Elixir/OTP in complete isolation.

**Requirements:**
- **Isolation:** Independent `mix.exs` inside `services/realtime-elixir`. Consume generated Protobuf definitions from `contracts/gen/elixir`. No direct access to Go's PostgreSQL tables—all state mutations go through Go Core gRPC.
- **OTP Supervision Tree:** Use `DynamicSupervisor` + `Registry` to spawn an isolated `GenServer` per active auction.
- **Crash Recovery:** If an auction `GenServer` crashes, it must automatically restart and hydrate its latest state (current highest bid, remaining time) from the Go Core Service.
- **Timer & Anti-Sniping:** Manage accurate server-side countdown timers inside the `GenServer`, broadcasting timer extensions when anti-sniping triggers, and executing settlement via gRPC when time expires.
- **WebSockets & Presence:** Phoenix Channels for client connections (with token auth and rate limiting) and Phoenix Presence to broadcast live viewer/bidder counts per auction room.
- **Testing & Docs:** ExUnit tests covering `GenServer` state transitions, anti-sniping extensions, and channel broadcasts. Update `services/realtime-elixir/AGENTS.md`.

---
# LEVEL 4: Admin Panel & Client UI (`apps/web`)
**Objective:** Build clean, responsive, real-time web interfaces using `[Phoenix LiveView / Next.js + TypeScript]`.

**Requirements:**
1. **Isolation:** Independent workspace/manifest inside `apps/web`. Strictly typed against `contracts/` schemas.
2. **Client Application:**
   - Live auction lobby with real-time status updates.
   - Auction room view: live countdown timer (synced with server), real-time bid feed, active participants counter (Presence), user balance/escrow display, and quick-bid buttons with optimistic UI feedback and error handling.
3. **Admin Panel (Protected by Auth/RBAC):**
   - Full CRUD for auctions (create, schedule, force-start, force-stop/cancel).
   - Live operational dashboard: active rooms, WebSocket connection counts, and real-time event stream.
   - **Demo Mode Control Panel:** Start/Stop emulation, configure number of concurrent auctions (`N`), number of bot clients (`M`), and bidding intensity/speed.
4. **Docs:** Update `apps/web/AGENTS.md` with component conventions and API client rules.

---
# LEVEL 5: Demo Mode (`services/bot-fleet`) & Production DevOps
**Objective:** Implement the isolated real-time load/demo emulator and containerize the entire stack.

**Requirements:**
- **Bot Fleet Service (`services/bot-fleet`, Go):**
  - Independent `go.mod`. Interacts with the platform **strictly as an external client** via public REST/WebSocket APIs (no direct DB or internal gRPC shortcuts).
  - Triggered via the Admin Panel or a startup flag.
  - Automatically seeds `N` diverse auctions with varying starting prices and durations.
  - Spawns `M` concurrent bot workers (goroutines), each opening a **real WebSocket connection** to the Elixir server.
  - Implements distinct behavioral strategies:
    - *Aggressive:* Bids immediately when outbid.
    - *Sniper:* Waits until the final seconds to trigger anti-sniping.
    - *Conservative:* Bids incrementally up to a randomized secret max budget.
  - Reacts dynamically to both other bots and real human users in real time.
  - Cleanly disconnects all WebSockets and halts goroutines when Demo Mode is stopped.
- **Containerization & DX:**
  - Independent multi-stage `Dockerfile`s per service (minimal images, non-root users, scoped build contexts).
  - `docker-compose.yml` bringing up PostgreSQL, Redis, Go Core, Elixir Realtime, UI, and Bot Fleet with a single command (`docker compose up --build`), complete with `healthcheck`s and automated DB migrations.
  - Root `Makefile` with targets (`proto`, `migrate`, `test-all`, `lint`, `up`, `down`) and a concise `README.md` with architecture overview, local URLs, and onboarding steps for both humans and AI agents.
  