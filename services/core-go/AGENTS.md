# `services/core-go/` — Agent Governance & Service Architecture

## Role & Ownership
`services/core-go` is the **authoritative transactional source of truth** for BidPulse. It is the ONLY service permitted to connect to PostgreSQL.

### Owned Domains
1. **Identity, Auth & RBAC:** User registration, Argon2id password hashing, opaque `__Host-bidpulse_session` cookies, CSRF token validation, single-use short-lived WebSocket tickets (`POST /api/v1/auth/ws-ticket`), and `VerifySession` gRPC RPC.
2. **Wallets & Escrow Ledger:** `wallets` (`available_cents`, `locked_cents`) and append-only `wallet_ledger` double-entry bookkeeping.
3. **Auctions, Bids & Anti-Sniping:** Auction lifecycle management, atomic bid validation, anti-sniping deadline extension, and authoritative auction settlement (`SettleAuction`).
4. **Idempotency:** Persistent `idempotency_keys` validation (`(scope, actor_id, idempotency_key)` + SHA-256 request hash conflict detection).
5. **Notifications & Transactional Outbox:** Atomic insertion of `notifications`, `notification_deliveries`, and `outbox_events` inside the same SQL transaction as bids/settlements; background Outbox Relay Worker (`LISTEN/NOTIFY` + 250ms fallback poll + `FOR UPDATE SKIP LOCKED`) publishing to Redis PubSub and dispatching SMTP/Mailpit emails and HMAC-SHA256 webhooks with exponential backoff.
6. **Audit Logs:** Immutable append-only `audit_logs` for admin actions, settlements, and security-sensitive events.
7. **Interfaces & Observability:** gRPC server (`AuctionService`), REST HTTP API, `/healthz`, `/readyz`, `/metrics` (Prometheus), and `slog` structured JSON logging.

## Concurrency & Database Invariants
- **Locking Order (Deadlock Prevention):**
  1. Lock `auctions` row first with `SELECT ... FROM auctions WHERE id = $1 FOR UPDATE`.
  2. Lock involved `wallets` rows in **strictly ascending `user_id` UUID order** (`ORDER BY user_id ASC FOR UPDATE`) when locking the new bidder's funds and releasing the previous high bidder's escrow.
- **Timeouts:** Every DB transaction MUST set `SET LOCAL lock_timeout = '2s'` and `SET LOCAL statement_timeout = '5s'`, backed by Go `context.WithTimeout`.
- **Escrow Invariant:** `available_cents >= 0`, `locked_cents >= 0`, and every wallet mutation MUST emit a corresponding `wallet_ledger` row with matching `balance_available_after` and `balance_locked_after`.
- **Anti-Sniping Rule:** Evaluated inside the bid transaction using PostgreSQL `NOW()` (or monotonic transaction timestamp) — if `ends_at - now <= anti_snipe_window_seconds` and `extension_count < max_extensions`, extend `ends_at = GREATEST(ends_at, now) + make_interval(secs => anti_snipe_extend_seconds)` and increment `extension_count`.
- **Transactional Outbox:** Never publish to Redis or send an email/webhook directly from an HTTP/gRPC handler before `COMMIT`. Always write `outbox_events` in the same SQL transaction and emit `NOTIFY outbox_wakeup` upon commit.

## Security Invariants
- Use `pgx` parameterized queries ONLY; string concatenation in SQL is forbidden.
- Connect to PostgreSQL as the least-privilege `bidpulse_app` role at runtime (never superuser). Enforce TLS/mTLS in production.
- Never log passwords, session tokens, CSRF tokens, WS tickets, or full webhook secrets in `slog`.
- Enforce RBAC (`admin` vs `bidder` vs `bot`) and resource ownership checks (`user_id == session.UserID`) right before data access.
- Never hardcode or provide literal fallback secrets for HMAC/signing/encryption keys.
- Tests MUST bind HTTP/gRPC listeners to `127.0.0.1` only.

## Local Commands (Active from Level 2+)
- `go test -race -v ./...`
- `go vet ./...`
- `golangci-lint run ./...`

## Forbidden Boundaries
- **DO NOT** import `services/bot-fleet` or reference `apps/web` / `services/realtime-elixir` code.
- **DO NOT** call `realtime-elixir` over HTTP or gRPC — publish events via the Transactional Outbox -> Redis PubSub only.
- **DO NOT** store or calculate currency using `float64`.
