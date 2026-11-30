# BidPulse System Architecture

## 1. System Context & Component Boundaries

BidPulse separates **transactional financial correctness** (`services/core-go` + PostgreSQL) from **high-concurrency real-time fan-out and timer orchestration** (`services/realtime-elixir` + OTP + Redis PubSub). External clients—both browser users (`apps/web`) and simulated load/demo bots (`services/bot-fleet`)—interact strictly over public HTTP/REST and Phoenix WebSocket APIs.

```mermaid
flowchart LR
  Browser["Browser User (Auction UI / Admin / Notifications)"] -->|"HTTPS + __Host- Cookie + CSRF"| WebBFF["apps/web (Next.js UI + BFF)"]
  Browser -->|"WSS + Single-Use Ticket"| ElixirGW["services/realtime-elixir (Phoenix + OTP)"]
  BotFleet["services/bot-fleet (Go Load & Demo Bots)"] -->|"HTTPS Cookie Auth"| CoreGo["services/core-go (Go Core API + Outbox)"]
  BotFleet -->|"WSS + Single-Use Ticket"| ElixirGW
  WebBFF -->|"Internal HTTP (REST Proxy)"| CoreGo
  WebBFF -->|"Control HTTP (Authenticated)"| BotFleet
  ElixirGW -->|"gRPC (PlaceBid, GetAuctionState, SettleAuction, VerifySession)"| CoreGo
  CoreGo -->|"ACID SQL + Row Locks + LISTEN/NOTIFY"| Postgres["PostgreSQL 16 (Primary Store)"]
  CoreGo -->|"Outbox Relay Publish + Rate Limit"| Redis["Redis 7 (PubSub + Rate Limits)"]
  Redis -->|"PubSub Fan-Out (auction, lobby, user)"| ElixirGW
  CoreGo -->|"SMTP (STARTTLS / Mailpit)"| Mailpit["Mailpit / SMTP"]
  CoreGo -->|"HTTPS + HMAC-SHA256"| Webhooks["External Webhooks"]
  Prom["Prometheus"] -->|"Scrape /metrics"| CoreGo
  Prom -->|"Scrape /metrics"| ElixirGW
  Prom -->|"Scrape /metrics"| BotFleet
```

### Boundary Rules
1. **Only `services/core-go` accesses PostgreSQL.** No other service holds database credentials or SQL drivers.
2. **Elixir is stateless with respect to durable money.** `AuctionServer` GenServers cache live auction state for low-latency broadcasts and manage T-60s / T-0 timers, while every bid mutation executes synchronously inside a PostgreSQL ACID transaction via gRPC `PlaceBid`.
3. **Zero Lost Events:** `services/core-go` writes domain and notification events to `outbox_events` inside the *same* database transaction as the bid or settlement. Rolled-back bids never emit notifications or broadcasts.

---

## 2. Critical Path: End-to-End Bid Submission & Notification Flow

```mermaid
sequenceDiagram
  autonumber
  actor ClientA as "Client A (Active Bidder)"
  actor ClientB as "Client B (Prev High Bidder)"
  participant Channel as "Elixir AuctionChannel"
  participant GenSrv as "Elixir AuctionServer (GenServer)"
  participant CoreGRPC as "Go Core gRPC (PlaceBid)"
  participant PG as "PostgreSQL (ACID Tx)"
  participant Relay as "Go Outbox Relay Worker"
  participant Redis as "Redis PubSub"
  participant UserCh as "Elixir UserChannel (user:B)"

  ClientA->>Channel: WS push "place_bid" (amount_cents, idempotency_key)
  Channel->>CoreGRPC: gRPC PlaceBid (auction_id, bidder_id=A, amount_cents, idempotency_key, trace_id)
  CoreGRPC->>PG: BEGIN TX (lock_timeout=2s, statement_timeout=5s)
  PG-->>CoreGRPC: Check idempotency_keys (scope, actor_id=A, key)
  CoreGRPC->>PG: SELECT auction ... FOR UPDATE
  CoreGRPC->>PG: SELECT wallets WHERE user_id IN (A, B) ORDER BY user_id ASC FOR UPDATE
  Note over PG: Validate status=ACTIVE, ends_at > NOW(),<br/>amount >= min_next_bid, available_cents >= required
  CoreGRPC->>PG: Lock A escrow + Release B escrow + Insert wallet_ledger entries
  CoreGRPC->>PG: Insert bid (ACCEPTED) + Mark prev bid OUTBID
  Note over PG: Anti-sniping check: if (ends_at - NOW()) <= window,<br/>extend ends_at += extend_seconds and increment extension_count
  CoreGRPC->>PG: Update auction (current_price, high_bidder=A, ends_at, version++)
  CoreGRPC->>PG: Insert notification (B: OUTBID) + delivery rows + outbox_events (bid_accepted, auction_extended?, user_notification)
  CoreGRPC->>PG: Update idempotency_keys=COMPLETED + NOTIFY outbox_wakeup + COMMIT
  PG-->>CoreGRPC: Commit OK (version, ends_at, extended, min_next_bid)
  CoreGRPC-->>Channel: PlaceBidResponse (accepted=true, bid_id, version, ends_at)
  Channel-->>ClientA: WS reply ok (bid_id, version)

  PG-->>Relay: LISTEN wakeup (or 250ms poll + FOR UPDATE SKIP LOCKED)
  Relay->>Redis: PUBLISH bidpulse:auction:{id} (BidAccepted + optional AuctionExtended)
  Relay->>Redis: PUBLISH bidpulse:lobby (AuctionSummaryUpdated)
  Relay->>Redis: PUBLISH bidpulse:user:{B} (UserNotification OUTBID + unread_count)
  Relay->>PG: Mark outbox_events PUBLISHED + dispatch SMTP/Webhook async

  Redis-->>GenSrv: RedisSubscriber -> Phoenix.PubSub -> AuctionServer
  GenSrv->>GenSrv: Guard version > state.version; reschedule T-60s / T-0 timers if extended
  GenSrv-->>Channel: Broadcast "bid_accepted" (and "auction_extended" if extended)
  Channel-->>ClientA: Push "bid_accepted" (live UI update)
  Channel-->>ClientB: Push "bid_accepted" (live UI update)

  Redis-->>UserCh: RedisSubscriber -> Phoenix.PubSub -> user:B
  UserCh-->>ClientB: Push "user_notification" (OUTBID toast + escrow released + unread badge)
```

---

## 3. Auction Lifecycle, Ending-Soon & Settlement Flow

```mermaid
sequenceDiagram
  autonumber
  participant GenSrv as "Elixir AuctionServer (GenServer)"
  participant CoreGRPC as "Go Core gRPC"
  participant PG as "PostgreSQL"
  participant Relay as "Go Outbox Relay Worker"
  participant Redis as "Redis PubSub"
  participant UserCh as "Elixir UserChannel"
  participant AuctionCh as "Elixir AuctionChannel"

  Note over GenSrv: Monotonic timer fires at T - 60s
  GenSrv->>CoreGRPC: gRPC NotifyEndingSoon (auction_id)
  CoreGRPC->>PG: TX: lock auction; if ending_soon_notified_at IS NULL,<br/>find distinct active bidders, insert AUCTION_ENDING_SOON notifications + outbox_events
  CoreGRPC-->>GenSrv: NotifyEndingSoonResponse (notified_count)
  Relay->>Redis: PUBLISH bidpulse:user:{bidder_id} (AUCTION_ENDING_SOON)
  Redis-->>UserCh: Push toast ("60s remaining on watched auction")

  Note over GenSrv: Monotonic timer fires at T = 0 (ends_at reached)
  GenSrv->>CoreGRPC: gRPC SettleAuction (auction_id, idempotency_key="settle:{id}:{version}")
  CoreGRPC->>PG: TX: SELECT auction FOR UPDATE; verify ends_at <= NOW()
  alt Has Winning Bid
    CoreGRPC->>PG: Capture winner locked_cents -> ESCROW_CAPTURE ledger entry
    CoreGRPC->>PG: Mark winning bid WON, losing bids LOST
    CoreGRPC->>PG: Update auction status=SETTLED, settled_at=NOW(), version++
    CoreGRPC->>PG: Insert AUCTION_WON (winner) + AUCTION_LOST (losing bidders) + outbox_events
  else No Bids
    CoreGRPC->>PG: Update auction status=NO_BIDS, settled_at=NOW(), version++
    CoreGRPC->>PG: Insert outbox_events (AuctionSettled NO_BIDS)
  end
  CoreGRPC-->>GenSrv: SettleAuctionResponse (status, winner_id, final_price_cents, version)
  Relay->>Redis: PUBLISH bidpulse:auction:{id} (AuctionSettled) + bidpulse:user:{participants}
  Redis-->>AuctionCh: Broadcast "auction_settled"
  Redis-->>UserCh: Push "user_notification" (AUCTION_WON / AUCTION_LOST)
```

### Anti-Sniping Timer Resynchronization
- If a bid arrives at `T - 3s` when `ending_soon_notified_at` was already set, `core-go` extends `ends_at` by `+15s`.
- `AuctionServer` receives the `BidAccepted` / `AuctionExtended` event with the higher `version` and new `ends_at`, cancels its existing T-0 settlement timer via `Process.cancel_timer/1`, and schedules a fresh timer for `max(0, DateTime.diff(new_ends_at, DateTime.utc_now(), :millisecond))`.
- Because `SettleAuction` in `core-go` re-checks `ends_at <= NOW()` inside the PostgreSQL row lock, even a stale timer race cannot settle an extended auction early.

---

## 4. Crash Recovery & Fault Tolerance

| Failure Scenario | Recovery Mechanism | Guarantee |
| :--- | :--- | :--- |
| **`AuctionServer` GenServer crashes** | `AuctionSupervisor` (`:one_for_one` `DynamicSupervisor`) restarts the process; `init/1` hydrates from `core-go` `GetAuctionState` gRPC and recomputes remaining timer ms. | Zero lost deadlines; automatic state resync. |
| **`realtime-elixir` node restarts** | `AuctionBootLoader` calls `ListActiveAuctions` gRPC on boot, spawns `AuctionServer`s for all `ACTIVE`/`SCHEDULED` auctions, and triggers `SettleAuction` immediately for any whose `ends_at <= NOW()`. | No orphaned auctions after node restart. |
| **Go Outbox Relay crashes mid-batch** | Claimed rows use `status = 'PROCESSING'` with a `locked_until` lease (30s). A restarted worker reclaims expired leases using `FOR UPDATE SKIP LOCKED` and retries with exponential backoff + jitter up to `max_attempts`, then moves failures to `DEAD_LETTER`. | At-least-once event delivery; zero lost notifications. |
| **Redis temporary disconnect** | `RedisSubscriber` reconnects with exponential backoff and triggers `AuctionServer` state refresh via `GetAuctionState` so missed broadcasts are reconciled by monotonic `version`. | Self-healing PubSub fan-out. |
| **Client temporary WS disconnect** | Browser/Bot reconnects with a fresh single-use WS ticket, rejoins `auction:<id>` and `user:<id>`, receives full `auction_state` snapshot and fetches unread notifications via REST. | Seamless UI resync. |
| **Graceful shutdown (`SIGTERM`)** | Go Core drains HTTP/gRPC listeners, finishes in-flight SQL commits, and stops the outbox worker via context cancellation. Elixir drains Phoenix endpoints and lets `AuctionServer`s terminate cleanly. | Zero aborted in-flight bid transactions. |

---

## 5. Observability Contract

- **Structured JSON Logging:**
  - Go (`log/slog` JSON handler) and Elixir (`Logger` JSON formatter) emit `timestamp`, `level`, `service`, `msg`, `trace_id`, `request_id`, plus domain IDs (`auction_id`, `user_id`, `bid_id`) — never passwords, session tokens, CSRF tokens, or raw PII.
- **Health & Readiness Endpoints:**
  - `GET /healthz`: Process liveness (`200 OK` if process loop is responsive).
  - `GET /readyz`: Dependency readiness (`core-go` probes PostgreSQL `SELECT 1` + Redis `PING`; `realtime-elixir` probes Redis + `core-go` gRPC connectivity; `bot-fleet` reports orchestrator readiness). Returns `503 Service Unavailable` when degraded.
- **Prometheus Metrics (`/metrics`):**
  - `core-go`: `bidpulse_bids_total{outcome}`, `bidpulse_bid_latency_seconds`, `bidpulse_outbox_pending`, `bidpulse_outbox_delivery_attempts_total{channel,status}`, `bidpulse_grpc_request_duration_seconds`.
  - `realtime-elixir`: `bidpulse_ws_connections_active`, `bidpulse_auction_servers_active`, `bidpulse_channel_push_latency_seconds`, `bidpulse_presence_viewers_total`.
  - `bot-fleet`: `bidpulse_bots_active`, `bidpulse_bot_bids_sent_total{outcome}`, `bidpulse_bot_ws_reconnects_total`.

---

## 6. Security Architecture & Verification Baseline

| Control Area | BidPulse Implementation |
| :--- | :--- |
| **Password Hashing** | Argon2id with unique OS-CSPRNG per-user salt; minimum 12-character strong password validation; credentials never logged or passed in URLs. |
| **Session & CSRF** | Opaque random session tokens hashed with SHA-256 in `user_sessions`; browser cookies issued by `apps/web` BFF with `__Host-bidpulse_session`, `HttpOnly`, `Secure`, `SameSite=Lax`, no `Domain`; synchronized `X-CSRF-Token` verified on all state-changing HTTP requests (`POST`, `PUT`, `PATCH`, `DELETE`). |
| **Session Termination** | Logout, password change, or user deactivation immediately revokes all active rows in `user_sessions`; frontend clears in-memory state and triggers a full redirect to `/login`. |
| **WebSocket Authentication** | Short-lived (30s TTL), single-use opaque ticket obtained via `POST /api/v1/auth/ws-ticket` (stored in Redis with `GETDEL`), passed only in Phoenix socket `connect` params (never long-lived JWTs in URLs), verified by `core-go` gRPC `VerifySession`. `UserChannel` enforces `socket.assigns.user_id == topic_user_id`. |
| **Authorization (RBAC & Ownership)** | Every REST and gRPC handler verifies authenticated identity and resource ownership (`user_id == session.UserID`) or role (`admin` for `/api/v1/admin/*`) directly adjacent to data access. |
| **Database Least Privilege & SQLi** | `pgx` parameterized queries exclusively; runtime connects as `bidpulse_app` (`SELECT, INSERT, UPDATE, DELETE` only — no DDL/superuser); TLS/mTLS required in production; SQL errors never returned to API clients. |
| **HTTP & Browser Hardening** | Strict CSP (`default-src 'self'; script-src 'self' 'nonce-...'; object-src 'none'; frame-ancestors 'none'`), `X-Frame-Options: DENY`, `X-Content-Type-Options: nosniff`, `Permissions-Policy: camera=(), microphone=(), geolocation=()`, `Cache-Control: no-store` on authenticated responses, strict CORS origin allow-list. |
| **XSS & PII Hygiene** | React JSX auto-escaping only (zero `dangerouslySetInnerHTML`, `innerHTML`, or native `alert/confirm/prompt`); masked emails/identifiers in shared displays; zero `localStorage`/`sessionStorage` token storage. |
| **Secret Management** | All secrets (`SESSION_HASH_PEPPER`, `WEBHOOK_ENCRYPTION_KEY`, DB/Redis credentials) injected from environment / KMS; production fails closed on missing secrets; local/test servers bind strictly to `127.0.0.1`. |
| **Future Auth & Media Extensions** | Planned production enhancements tracked for post-MVP hardening: OAuth2/OIDC provider login, MFA/TOTP enrollment, HIBP k-anonymity leaked-password checks, and magic-byte + sandboxed AV/CDR scanning if user-uploaded auction images are added. |
