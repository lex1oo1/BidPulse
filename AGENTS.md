# BidPulse — AI Agent & Engineering Governance

> **Compatibility:** `.cursorrules` and `CLAUDE.md` symlink directly to this file (`AGENTS.md`). Always read this file and the target service's local `AGENTS.md` before modifying any file.

## Git Workflow & Commit Hygiene (GitFlow)
- **Branching Strategy (Strict GitFlow):**
  - `main` — production-ready releases only (never commit directly).
  - `develop` — integration branch for completed levels/features.
  - `feature/<scope>-<short-name>` — branch off `develop` for every distinct task/module (e.g., `feature/core-go-bidding-engine`, `feature/elixir-auction-genserver`, `feature/web-admin-panel`).
  - Merge completed feature branches back into `develop` via `--no-ff` only after all tests and linters pass.
- **Atomic Commits (Conventional Commits):**
  - Every commit must represent one logical, self-contained, compilable change (e.g., schema migration, domain model, gRPC handler, unit tests — as separate commits).
  - Never bundle unrelated services or multiple features into a single commit.
  - Format: `<type>(<scope>): <concise description>`
    - Types: `feat`, `fix`, `refactor`, `test`, `docs`, `chore`, `ci`
    - Scopes: `contracts`, `core-go`, `realtime-elixir`, `bot-fleet`, `web`, `infra`
    - Example: `feat(core-go): implement atomic bid placement with row-level lock`
- **Pre-Commit Verification:** Before committing, always run the affected service's linter and tests (`go test -race ./...`, `mix test`, etc.). Never commit broken code.

---

## Project Overview & Polyglot Architecture
BidPulse is a production-ready, real-time English auction platform built as an isolated polyglot microservices monorepo:

- **`services/core-go` (Go):** Authoritative source of truth for users, authentication/sessions, wallets & escrow ledger, auctions, atomic bid validation & persistence, anti-sniping calculations, idempotency keys, transactional outbox + relay worker, notification history/delivery (Email via SMTP/Mailpit + HMAC Webhooks), and audit logs. Exposes gRPC (`AuctionService`) and REST HTTP APIs.
- **`services/realtime-elixir` (Elixir / Phoenix + OTP):** Real-time WebSocket gateway, per-auction `GenServer` state machines (`AuctionServer` under `DynamicSupervisor`), authoritative countdown timers, T-60s ending-soon triggers, T-0 settlement orchestration, Phoenix Presence, `user:<user_id>` notification channel, and `Phoenix.PubSub` fan-out backed by Redis PubSub.
- **`services/bot-fleet` (Go):** Isolated load-testing and Demo Mode orchestrator whose bots act strictly as external HTTP + WebSocket clients.
- **`apps/web` (TypeScript / Next.js + BFF):** Bidder Auction Room UI, persistent Notification Center + real-time toasts, Wallet view, and Admin Panel (auction management + Demo Mode controls).
- **`contracts/`:** Single source of truth for inter-service Protobuf/gRPC, versioned WebSocket JSON Schemas, and OpenAPI v1 specifications.
- **`infra/`:** PostgreSQL SQL migrations, Docker Compose definitions, Prometheus scrape configuration, and repo-wide verification scripts.
- **`docs/`:** Architecture diagrams, data model documentation, and Architecture Decision Records (ADRs).

---

## Monorepo Map

| Path | Scope | Owner / Stack | Local Guide |
| :--- | :--- | :--- | :--- |
| `contracts/` | `contracts` | Buf Protobuf, JSON Schema Draft 2020-12, OpenAPI 3.1 | [`contracts/AGENTS.md`](contracts/AGENTS.md) |
| `services/core-go/` | `core-go` | Go (gRPC + REST + PostgreSQL + Redis + Outbox) | [`services/core-go/AGENTS.md`](services/core-go/AGENTS.md) |
| `services/realtime-elixir/` | `realtime-elixir` | Elixir / Phoenix + OTP (`GenServer`, Channels, Presence) | [`services/realtime-elixir/AGENTS.md`](services/realtime-elixir/AGENTS.md) |
| `services/bot-fleet/` | `bot-fleet` | Go (External HTTP + WebSocket Bot Fleet) | [`services/bot-fleet/AGENTS.md`](services/bot-fleet/AGENTS.md) |
| `apps/web/` | `web` | Next.js / TypeScript + Same-Origin BFF | [`apps/web/AGENTS.md`](apps/web/AGENTS.md) |
| `infra/` | `infra` | PostgreSQL migrations, Docker Compose, Prometheus, scripts | — |
| `docs/` | `infra` | Architecture, Data Model, ADRs | — |

---

## Strict Service Isolation Rules
1. **Self-Contained Services:** Each service (`core-go`, `realtime-elixir`, `bot-fleet`, `apps/web`) MUST maintain its own dependency manifest (`go.mod`, `mix.exs`, `package.json`), linter configuration, test suite, and `Dockerfile`.
2. **Zero Cross-Service Internal Imports:** Services MUST NEVER import packages, modules, types, or internal directories from another service. All cross-service schemas live exclusively in `contracts/` and its generated outputs (`contracts/gen/`).
3. **Database Ownership Boundary:** ONLY `services/core-go` may connect to PostgreSQL. `services/realtime-elixir`, `services/bot-fleet`, and `apps/web` MUST NEVER hold PostgreSQL credentials, run Ecto/SQL queries, or read/write database tables directly.
4. **Transport Boundaries:**
   - `realtime-elixir` -> `core-go`: synchronous gRPC (`AuctionService`) ONLY.
   - `core-go` -> `realtime-elixir`: asynchronous events via PostgreSQL Transactional Outbox -> Redis PubSub ONLY.
   - `bot-fleet` & `apps/web` -> platform: public HTTP REST API and Phoenix WebSocket endpoints ONLY.
5. **Automated Enforcement:** Always run `make check-isolation` (`infra/scripts/check-isolation.sh`) before merging any feature branch.

---

## Contract-First Workflow
Never modify wire payloads in a single service independently. Always follow this exact sequence:
1. Edit the canonical contract in `contracts/proto/bidpulse/v1/`, `contracts/schemas/ws/v1/`, or `contracts/openapi/v1/api.yaml`.
2. Run `make contracts-lint` to validate Protobuf lint/breaking rules and JSON Schema integrity.
3. Run `make contracts-gen` to regenerate language bindings under `contracts/gen/`.
4. Commit contract + generated changes under scope `contracts`.
5. Update the producer service first, then update consumer services on their respective feature branches.

---

## Security & Production Non-Negotiables
1. **No Placeholders or Shortcuts:** Zero `// TODO` / `TODO` placeholders, zero mock shortcuts in bidding/escrow/concurrency paths, zero hardcoded secrets or literal fallback secrets (`os.Getenv("SECRET") || "dev"` is strictly forbidden).
2. **Authentication & Sessions:**
   - Passwords MUST be hashed with Argon2id (unique per-user salt, enforced minimum 12-character strong passwords).
   - Browser sessions use hardened `__Host-bidpulse_session` cookies (`HttpOnly`, `Secure`, `SameSite=Lax`, no `Domain`) via the `apps/web` BFF + synchronized CSRF tokens (`X-CSRF-Token`) on all state-changing HTTP requests.
   - Tokens MUST NEVER be stored in `localStorage` or `sessionStorage`, nor passed in URL query strings.
   - WebSocket connections authenticate using a short-lived, single-use opaque ticket obtained via `POST /api/v1/auth/ws-ticket` and verified via gRPC `VerifySession`.
3. **Concurrency & Financial Integrity:**
   - All monetary values use integer minor units (`int64` `*_cents`) plus ISO-4217 currency code; never use floating-point math for money.
   - Every state-mutating command requires a client-supplied `idempotency_key`.
   - Bid placement uses PostgreSQL pessimistic row-level locking (`SELECT ... FOR UPDATE` on `auctions`, deterministic ascending `user_id` lock order on `wallets`) inside a single ACID transaction with double-entry `wallet_ledger` records and `outbox_events`.
4. **Database & Input Safety:** Parameterized SQL only; least-privilege runtime DB role (`bidpulse_app`); mTLS required for production PostgreSQL connections; strict allow-list input validation; never expose SQL errors or stack traces to clients.
5. **Frontend & HTTP Hardening:** Strict Content Security Policy (no `unsafe-inline` or `unsafe-eval`), `X-Frame-Options: DENY`, `X-Content-Type-Options: nosniff`, `Cache-Control: no-store` on authenticated APIs, strict CORS origin allow-list, PII masking in UI, React JSX auto-escaping only (no `dangerouslySetInnerHTML`, `innerHTML`, `alert`, `confirm`, `prompt`), and `127.0.0.1` binding for local/test servers.
6. **Observability:** Structured JSON logs (`slog` in Go, JSON `Logger` in Elixir) carrying `trace_id` and `request_id` without logging credentials or PII; `/healthz`, `/readyz`, and `/metrics` exposed on every backend service.

---

## Global `make` Commands
- `make help` — List all available targets.
- `make check-isolation` — Verify zero cross-service internal imports or boundary leaks.
- `make contracts-lint` — Lint Protobuf definitions and validate WebSocket JSON Schemas + OpenAPI spec.
- `make contracts-gen` — Generate Go and Elixir stubs from `contracts/proto/`.
- `make infra-up` / `make infra-down` — Start/stop local PostgreSQL, Redis, Mailpit, and Prometheus via Docker Compose.
- `make migrate-up` / `make migrate-down` — Apply or roll back PostgreSQL migrations in `infra/migrations/`.
- `make test` — Run all service test suites independently.
- `make lint` — Run all service linters and isolation checks.
- `make verify-level1` — Validate contracts, schemas, migrations, isolation, and compose config.

---

## Forbidden Actions (Do-Not-Touch Boundaries)
- **NEVER** commit directly to `main`.
- **NEVER** write code for the next implementation level before the current level is explicitly approved.
- **NEVER** import `services/core-go` packages inside `services/bot-fleet` or `apps/web`, or import `pgx`/SQL drivers inside `services/bot-fleet` or `services/realtime-elixir`.
- **NEVER** let `services/realtime-elixir` accept a bid locally without synchronous `core-go` gRPC `PlaceBid` confirmation.
- **NEVER** modify `infra/migrations/*.sql` after a migration has been committed and applied to shared environments — always create a new numbered migration pair.
- **NEVER** bind Docker services or test servers to `0.0.0.0` in local/test configurations, and NEVER commit `.env` files or secrets.

---

## Code Quality, Linting & Best Practices

> **Completion Gate (Mandatory):** **A task is only considered complete after all applicable verification commands below run and pass without errors.** Never skip checks after editing `.go`, `.ex`, or `.exs` files.

### Go (`services/core-go`, `services/bot-fleet`)
- **Mandatory Idioms:**
  - **Explicit Error Handling:** Never ignore returned errors with `_`; wrap and propagate errors with meaningful context (`fmt.Errorf("...: %w", err)`).
  - **Context Propagation:** Pass `context.Context` as the first parameter in all I/O, database, gRPC, and network functions.
  - **Goroutine Lifecycle Safety:** Prevent goroutine leaks by tying every background goroutine to a cancellable `context.Context`, bounded worker pools, and deterministic shutdown (`sync.WaitGroup` / done channels).
  - **Resource Cleanup:** Always close resources promptly with `defer` (HTTP response bodies, DB rows/transactions/pools, files, listeners, and `time.Ticker`s).
  - **Minimal Global State:** Avoid package-level mutable state; inject dependencies explicitly via constructors and config structs.
- **Linter Configurations:** Service-specific rules live in [`services/core-go/.golangci.yml`](services/core-go/.golangci.yml) and [`services/bot-fleet/.golangci.yml`](services/bot-fleet/.golangci.yml). Never hand-edit generated stubs under `contracts/gen/go/`.
- **Mandatory Post-Edit Verification** *(run inside each modified Go module)*:
  1. `gofmt -s -w .`
  2. `go vet ./...`
  3. `golangci-lint run ./...` *(when `golangci-lint` is installed in the environment)*
  4. `go test -race ./...`

### Elixir (`services/realtime-elixir`)
- **Mandatory Idioms:**
  - **Pattern Matching Over Nesting:** Prefer idiomatic pattern matching in function heads, `case`, and `with` clauses over nested `if`/`cond` blocks.
  - **Clean Pipelines:** Start `|>` pipelines from raw data and chain small, single-purpose transformations.
  - **OTP Architecture:** Separate pure functional domain logic from OTP process boundaries (`GenServer`, `DynamicSupervisor`, `Supervisor`, `Registry`) and keep callbacks non-blocking.
  - **"Let It Crash":** Rely on OTP supervision trees and `:transient`/`:permanent` restart strategies rather than wrapping normal control flow in defensive `try/rescue` blocks.
- **Formatter & Linter Configurations:** Governed by [`services/realtime-elixir/.formatter.exs`](services/realtime-elixir/.formatter.exs) and [`services/realtime-elixir/.credo.exs`](services/realtime-elixir/.credo.exs) (`strict: true`). Never hand-edit generated bindings under `contracts/gen/elixir/`.
- **Mandatory Post-Edit Verification** *(run inside `services/realtime-elixir/`)*:
  1. `mix format --check-formatted` *(run `mix format` first after edits)*
  2. `mix compile --warnings-as-errors`
  3. `mix credo --strict` *(when `credo` is configured in `mix.exs`)*
  4. `mix test`

### Logging Standards
- **Logger Initialization & Output Formats:**
  - **Go:** Standardize on `log/slog` via `internal/observability.NewLoggerWithOptions` (`LOG_LEVEL` defaulting to `info`; `LOG_FORMAT` defaulting to `json` in `production` and `text` in `development`/`test`). Set `slog.SetDefault(logger)` at startup.
  - **Elixir:** Standardize on Elixir's built-in `Logger` configured with `RealtimeElixir.Observability.JsonFormatter` in `config.exs`/`prod.exs` (supporting `LOG_LEVEL` in `runtime.exs`), readable console `Logger.Formatter` in `dev.exs`, and `:phoenix, :filter_parameters` redaction.
- **Context & Metadata Propagation:**
  - **Go:** Always use contextual `slog` methods (`InfoContext`, `WarnContext`, `ErrorContext`, `DebugContext`) with `context.Context` and structured attributes (`slog.String`, `slog.Int64`, `slog.Duration`). Request middleware and gRPC interceptors automatically inject `trace_id` and `request_id` via `observability.WithTraceContext`.
  - **Elixir:** Propagate structured metadata via `Logger.metadata/1` (`auction_id`, `user_id`, `request_id`, `trace_id`, `channel`) and per-call keyword metadata (`reason`, `channel`). Use lazy functions (`Logger.debug(fn -> ... end)`) for expensive debug formatting.
  - **OTP Lifecycle Logging:** `GenServer`s MUST log abnormal `terminate/2` reasons (ignoring `:normal`, `:shutdown`, `{:shutdown, _}`) and unexpected `handle_info/2` messages with bounded `inspect/1` output and domain IDs (`auction_id`), without dumping full state structs or secrets.
- **Forbidden Logging Patterns:**
  - **NEVER** use `fmt.Print*`, `log.Print*`, `IO.puts`, `IO.inspect`, or `dbg/1` in application code.
  - **NEVER** log secrets, passwords, session tokens, CSRF tokens, WS tickets, cookies, `DATABASE_URL` credentials, or raw PII; keep redaction lists (`sensitiveAttrKeys` in Go, `@scrubbed_keys` and `:filter_parameters` in Elixir) up to date.
- **Log-Level Guidelines:**
  - `debug`: High-frequency or verbose diagnostics (hydration details, socket/channel lifecycle), disabled in production by default.
  - `info`: Service startup/shutdown, HTTP/gRPC request summaries, and significant state milestones.
  - `warn` / `warning`: Recoverable/transient errors, rejected client auth/bids, reconnect retries, and unexpected OTP messages.
  - `error`: Panic recoveries, exhausted retries, unhandled/abnormal process terminations, and unrecoverable infrastructure errors.
