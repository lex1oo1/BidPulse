# `services/core-go/` — Agent Governance & Service Architecture

## Role & Ownership
`services/core-go` is the **authoritative transactional source of truth** for BidPulse. It is the ONLY service permitted to connect to PostgreSQL.

### Package Layout (Clean Architecture)
- `cmd/core-go/main.go` — Service entrypoint, configuration wiring, graceful `SIGINT`/`SIGTERM` shutdown.
- `internal/config/` — Strict environment loader (fails closed in `production` if required secrets or `DATABASE_URL` are missing; ephemeral CSPRNG warning fallback only in `development`/`test`).
- `internal/observability/` — Structured `log/slog` JSON logging (`trace_id`, `request_id`) and dedicated Prometheus registry (`/metrics`).
- `internal/domain/` — Core models, integer `*_cents` money types, pure `MinNextBidCents` / `EvaluateAntiSniping` rules, password strength validation, and typed domain errors.
- `internal/security/` — Argon2id hashing (`m=65536,t=3,p=2`), HMAC-SHA256 session/CSRF token hashing, AES-256-GCM webhook secret encryption, HMAC webhook signing, and single-use `WSTicketStore` (`RedisWSTicketStore` via atomic `GETDEL` + `MemoryWSTicketStore`).
- `internal/repository/` — Repository interfaces, `pgx/v5` PostgreSQL implementation (`postgres/`), and thread-safe in-memory implementation (`memory/`).
- `internal/service/` — `AuthService`, `AuctionService`, `WalletService`, `NotificationService`, `AuditService`, and `OutboxRelay` (`LISTEN outbox_wakeup` + 250ms fallback poll, `FOR UPDATE SKIP LOCKED`, exponential backoff + jitter, SMTP/Mailpit, and signed HTTPS webhooks).
- `internal/transport/grpc/` — `bidpulse.v1.AuctionService` gRPC server consuming `contracts/gen/go`.
- `internal/transport/http/` — Hardened REST API (`__Host-bidpulse_session` cookies, synchronized `X-CSRF-Token`, RBAC, rate limiting, strict CSP/CORS/security headers, `/healthz`, `/readyz`, `/metrics`).

## Concurrency & Database Invariants
- **Locking Order (Deadlock Prevention):**
  1. Lock `auctions` row first with `SELECT ... FROM auctions WHERE id = $1 FOR UPDATE`.
  2. Lock involved `wallets` rows in **strictly ascending `user_id` UUID order** (`ORDER BY user_id ASC FOR UPDATE`) when locking the new bidder's funds and releasing the previous high bidder's escrow.
- **Timeouts:** Every PostgreSQL transaction sets `SET LOCAL lock_timeout = '2s'` and `SET LOCAL statement_timeout = '5s'`.
- **Escrow Invariant:** `available_cents >= 0`, `locked_cents >= 0`, and every wallet mutation inserts a matching double-entry `wallet_ledger` row.
- **Anti-Sniping Rule:** Evaluated inside `PlaceBidTx` using PostgreSQL `NOW()` — if `ends_at - now <= anti_snipe_window_seconds` and `extension_count < max_extensions`, extends `ends_at` by `anti_snipe_extend_seconds` and increments `extension_count`.
- **Transactional Outbox:** `outbox_events` and `notifications` are written inside the bid/settlement SQL transaction and signaled via `pg_notify('outbox_wakeup', '')` on commit.

## Security Invariants
- Use `pgx/v5` parameterized queries ONLY; string concatenation in SQL is forbidden.
- Runtime connects as least-privilege `bidpulse_app` role (never superuser). Enforce TLS/mTLS in production.
- Never log passwords, session tokens, CSRF tokens, WS tickets, or full webhook secrets in `slog`.
- Enforce RBAC (`admin` vs `bidder` vs `bot`) and resource ownership checks (`user_id == session.UserID`) right before data access.
- Bind local/test listeners strictly to `127.0.0.1` or `bufconn`.

## Build, Lint & Test Commands
- **Build:** `cd services/core-go && go build ./cmd/core-go`
- **Vet:** `cd services/core-go && go vet ./...`
- **Unit & Concurrency Race Suite:** `cd services/core-go && go test -race -v -count=1 ./...`
- **PostgreSQL Integration Suite (optional when DB is running):** `TEST_DATABASE_URL="postgres://..." go test -race -v ./internal/repository/postgres`
- **Docker Build (repo root context):** `docker build -f services/core-go/Dockerfile -t bidpulse/core-go:local .`

## Forbidden Boundaries
- **DO NOT** import `services/bot-fleet` or reference `apps/web` / `services/realtime-elixir` code.
- **DO NOT** call `realtime-elixir` over HTTP or gRPC — publish events via the Transactional Outbox -> Redis PubSub only.
- **DO NOT** store or calculate currency using `float64`.
