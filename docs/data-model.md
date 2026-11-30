# BidPulse Data Model & Transactional Invariants

## 1. Entity-Relationship Overview

```mermaid
erDiagram
  users ||--o{ user_sessions : "has"
  users ||--|| wallets : "owns"
  users ||--o{ auctions : "sells"
  users ||--o{ bids : "places"
  users ||--o{ wallet_ledger : "records"
  users ||--o{ notifications : "receives"
  users ||--o| user_notification_preferences : "configures"
  users ||--o{ audit_logs : "triggers"

  auctions ||--o{ bids : "contains"
  auctions ||--o{ wallet_ledger : "references"
  auctions ||--o{ notifications : "relates_to"
  bids ||--o{ wallet_ledger : "causes"
  notifications ||--o{ notification_deliveries : "dispatches"

  users {
    uuid id PK
    citext email UK
    varchar display_name
    text password_hash
    varchar role
    boolean is_active
    timestamptz created_at
    timestamptz updated_at
  }

  wallets {
    uuid user_id PK,FK
    char currency
    bigint available_cents
    bigint locked_cents
    bigint version
    timestamptz updated_at
  }

  auctions {
    uuid id PK
    uuid seller_id FK
    varchar title
    char currency
    bigint starting_price_cents
    bigint min_increment_cents
    bigint current_price_cents
    uuid current_high_bid_id FK
    uuid current_high_bidder_id FK
    integer bid_count
    varchar status
    timestamptz starts_at
    timestamptz original_ends_at
    timestamptz ends_at
    integer extension_count
    timestamptz ending_soon_notified_at
    bigint version
  }

  bids {
    uuid id PK
    uuid auction_id FK
    uuid bidder_id FK
    bigint amount_cents
    varchar idempotency_key
    varchar status
    boolean triggered_extension
    timestamptz created_at
  }

  wallet_ledger {
    uuid id PK
    uuid user_id FK
    uuid auction_id FK
    uuid bid_id FK
    varchar entry_type
    bigint delta_available_cents
    bigint delta_locked_cents
    bigint balance_available_after
    bigint balance_locked_after
    varchar idempotency_key UK
    timestamptz created_at
  }

  idempotency_keys {
    varchar scope PK
    uuid actor_id PK
    varchar idempotency_key PK
    bytea request_hash
    varchar status
    integer response_code
    jsonb response_payload
    timestamptz expires_at
  }

  notifications {
    uuid id PK
    uuid user_id FK
    uuid auction_id FK
    varchar type
    varchar title
    text body
    jsonb metadata
    varchar dedupe_key UK
    timestamptz read_at
    timestamptz created_at
  }

  outbox_events {
    bigserial id PK
    uuid event_id UK
    varchar aggregate_type
    uuid aggregate_id
    varchar event_type
    varchar routing_key
    jsonb payload
    varchar status
    integer attempt_count
    timestamptz next_attempt_at
    timestamptz locked_until
  }

  notification_deliveries {
    uuid id PK
    uuid notification_id FK
    varchar channel
    text destination
    varchar status
    integer attempt_count
    timestamptz next_attempt_at
  }
```

---

## 2. Table Specifications & Index Rationale

### `users` & `user_sessions`
- `email` uses `CITEXT` with a `UNIQUE` constraint to guarantee case-insensitive uniqueness without application-side normalization bugs.
- `role` is restricted via `CHECK (role IN ('bidder', 'admin', 'bot'))`.
- `user_sessions` stores `token_hash` (SHA-256 of opaque session secret) and `csrf_token_hash` (`BYTEA`), never raw tokens. Partial index `idx_user_sessions_active_user` on `(user_id) WHERE revoked_at IS NULL` accelerates bulk session invalidation on logout or account deactivation.

### `wallets` & `wallet_ledger`
- `wallets` stores integer minor units (`available_cents`, `locked_cents`) with `CHECK (available_cents >= 0)` and `CHECK (locked_cents >= 0)`.
- `wallet_ledger` is strictly **append-only** and records every balance transition (`DEPOSIT`, `ESCROW_LOCK`, `ESCROW_RELEASE`, `ESCROW_CAPTURE`, `REFUND`, `ADMIN_ADJUST`), including post-transaction snapshots (`balance_available_after`, `balance_locked_after`) and a unique `idempotency_key`.
- Composite index `idx_wallet_ledger_user_created_desc` on `(user_id, created_at DESC)` serves paginated wallet history queries cleanly.

### `auctions` & `bids`
- `auctions` enforces temporal invariants (`original_ends_at > starts_at`, `ends_at >= original_ends_at`, `extension_count <= max_extensions`), positive pricing (`starting_price_cents > 0`, `min_increment_cents > 0`), and a monotonic `version` counter used by Elixir `AuctionServer`s to discard stale out-of-order events.
- Partial index `idx_auctions_active_ends_at` on `(ends_at ASC) WHERE status = 'ACTIVE'` supports fast boot recovery and settlement sweeps.
- `bids` enforces `UNIQUE (bidder_id, idempotency_key)` as a database-level backstop against duplicate submissions, plus `idx_bids_auction_amount_desc (auction_id, amount_cents DESC, created_at ASC)` for bid ladder queries and `idx_bids_auction_bidder (auction_id, bidder_id)` for fast retrieval of distinct active bidders on `AUCTION_ENDING_SOON` and `AUCTION_LOST` fan-out.

### `idempotency_keys`
- Primary key `(scope, actor_id, idempotency_key)` isolates keys per operation type (e.g., `place_bid`, `settle_auction`, `create_auction`, `deposit`) and actor.
- `request_hash` (SHA-256 of canonical request parameters) detects payload reuse mismatches: if the same key arrives with a different `request_hash`, `core-go` returns `IDEMPOTENCY_CONFLICT` (`409 Conflict`). If identical and `COMPLETED`, `core-go` replays `response_payload`.

### `notifications`, `user_notification_preferences`, `notification_deliveries`
- `notifications.dedupe_key` (`UNIQUE`, nullable) prevents duplicate `AUCTION_ENDING_SOON` or `AUCTION_WON`/`AUCTION_LOST` rows across retries (e.g., `ending_soon:{auction_id}:{user_id}`).
- Partial index `idx_notifications_user_unread ON notifications (user_id) WHERE read_at IS NULL` enables O(unread) badge counter queries.
- `user_notification_preferences` restricts `webhook_url` to `HTTPS` (`webhook_url ~ '^https://'`) and stores encrypted HMAC signing secrets (`webhook_secret_encrypted BYTEA`).
- `notification_deliveries` tracks per-channel (`IN_APP`, `EMAIL`, `WEBHOOK`) retry state independently of the outbox so a slow SMTP or failing webhook never blocks Redis PubSub real-time fan-out.

### `outbox_events` & `audit_logs`
- `outbox_events` uses `BIGSERIAL` ordering, `routing_key` (e.g., `bidpulse.auction.<id>`, `bidpulse.user.<id>`, `bidpulse.lobby`), and a partial poll index `idx_outbox_events_poll ON outbox_events (next_attempt_at, id) WHERE status IN ('PENDING', 'PROCESSING')`.
- `audit_logs` records all privileged actions, settlements, cancellations, and demo runs with `actor_id`, `actor_role`, `resource_type`, `resource_id`, `request_id`, and `ip_address`.

---

## 3. Concurrency, Escrow Accounting & Deadlock Prevention

### Escrow Accounting Rules
Let $B_{\text{new}}$ be a valid bid of amount $A$ by bidder $U_{\text{new}}$ on an auction currently led by bidder $U_{\text{prev}}$ at amount $P_{\text{prev}}$:

1. **First bid on auction ($U_{\text{prev}} = \varnothing$):**
   - Lock $A$ from $U_{\text{new}}$: `available_cents -= A`, `locked_cents += A`.
   - Insert 1 `ESCROW_LOCK` ledger row.
2. **Bidder raises their own high bid ($U_{\text{new}} = U_{\text{prev}}$):**
   - Policy: rejected with `ALREADY_HIGHEST_BIDDER` to prevent artificial self-shilling / timer farming.
3. **New bidder outbids previous bidder ($U_{\text{new}} \neq U_{\text{prev}}$):**
   - Lock $A$ on $U_{\text{new}}$: `available_cents -= A`, `locked_cents += A` (`ESCROW_LOCK`).
   - Release $P_{\text{prev}}$ on $U_{\text{prev}}$: `locked_cents -= P_{\text{prev}}`, `available_cents += P_{\text{prev}}` (`ESCROW_RELEASE`).
4. **Settlement (`SETTLED`):**
   - Capture winner's locked $P_{\text{final}}$: `locked_cents -= P_{\text{final}}` (`ESCROW_CAPTURE`), and credit seller's wallet `available_cents += P_{\text{final}}` (`REFUND`/`SETTLEMENT` or `ADMIN_ADJUST`—recorded cleanly in `wallet_ledger`).

### Deadlock-Free Locking Proof
Suppose concurrent bids arrive on the same auction where Bidder X outbids Bidder Y while another auction or wallet operation involves X and Y in reverse order:
- Every transaction first acquires the `auctions` row lock (`SELECT ... FOR UPDATE`).
- Next, it collects all distinct `user_id`s whose `wallets` rows must be updated (`{U_new, U_prev}`), sorts them in **strictly ascending UUID lexicographical order**, and executes `SELECT user_id, available_cents, locked_cents FROM wallets WHERE user_id = ANY($1) ORDER BY user_id ASC FOR UPDATE`.
- Because all transactions acquire wallet locks in a globally consistent total order (`user_id ASC`), circular wait cycles cannot form, eliminating PostgreSQL `40P01` deadlocks between competing wallet operations.

---

## 4. Transactional Outbox State Machine

1. Business transaction inserts `outbox_events` row with `status = 'PENDING'`, `next_attempt_at = NOW()`.
2. On commit, transaction executes `SELECT pg_notify('outbox_wakeup', '')`.
3. Outbox Relay Worker wakes immediately on `LISTEN outbox_wakeup` (or every 250ms fallback tick) and claims up to 100 rows using:
   ```sql
   UPDATE outbox_events
   SET status = 'PROCESSING',
       locked_until = NOW() + INTERVAL '30 seconds'
   WHERE id IN (
     SELECT id
     FROM outbox_events
     WHERE (status = 'PENDING' AND next_attempt_at <= NOW())
        OR (status = 'PROCESSING' AND locked_until <= NOW())
     ORDER BY id ASC
     LIMIT 100
     FOR UPDATE SKIP LOCKED
   )
   RETURNING *;
   ```
4. Worker publishes to Redis PubSub (`routing_key`) and enqueues/triggers external delivery handlers.
5. On success: `status = 'PUBLISHED'`, `published_at = NOW()`.
6. On failure: increment `attempt_count`; if `attempt_count >= max_attempts` mark `DEAD_LETTER`, else reset `status = 'PENDING'`, `locked_until = NULL`, and set `next_attempt_at = NOW() + exponential_backoff_with_jitter`.
