# C4 Level 4 — Code, Behavioral UML & Hardened Deployment

**Audience:** Core Implementers, Database/Distributed Systems Engineers, Security Auditors.  
**Goal:** Specify exact UML class/module structure, finite state machines, transactional call sequences, and container deployment controls.

---

## 1. UML Class & Module Diagram (Core Domain & OTP Actor Model)

```mermaid
classDiagram
  class Auction {
    +UUID id
    +UUID seller_id
    +string title
    +int64 starting_price_cents
    +int64 min_increment_cents
    +int64* reserve_price_cents
    +int64 current_price_cents
    +UUID* current_high_bidder_id
    +int32 bid_count
    +AuctionStatus status
    +Time ends_at
    +int32 extension_count
    +int64 version
  }

  class Wallet {
    +UUID user_id
    +string currency
    +int64 available_cents
    +int64 locked_cents
    +int64 version
  }

  class WalletLedgerEntry {
    +UUID id
    +UUID user_id
    +LedgerEntryType entry_type
    +int64 delta_available_cents
    +int64 delta_locked_cents
    +int64 balance_available_after
    +int64 balance_locked_after
    +string idempotency_key
  }

  class IdempotencyKey {
    +string scope
    +UUID actor_id
    +string idempotency_key
    +bytes request_hash
    +string status
    +bytes response_payload
  }

  class AuctionService {
    +CreateAuction(ctx, input) Auction
    +CancelAuction(ctx, actor, id) Auction
    +PlaceBid(ctx, input) PlaceBidResult
    +SettleAuction(ctx, id, key, trace) SettleAuctionResult
    +NotifyEndingSoon(ctx, id, sec, trace) EndingSoonResult
  }

  class BiddingEngine {
    <<interface>>
    +PlaceBidTx(ctx, input) PlaceBidResult
    +SettleAuctionTx(ctx, id, key, trace) SettleAuctionResult
  }

  class ElixirAuctionServer {
    <<GenServer :transient>>
    +snapshot map
    +timerRef ending_soon_ref
    +timerRef settle_ref
    +apply_bid_accepted(id, event)
    +apply_auction_settled(id, event)
    +handle_continue(:hydrate, state)
  }

  Auction "1" *-- "0..*" WalletLedgerEntry : records
  Wallet "1" --> "0..*" WalletLedgerEntry : mutates
  AuctionService --> BiddingEngine : delegates ACID tx
  BiddingEngine ..> Auction : locks FOR UPDATE
  BiddingEngine ..> Wallet : locks ORDER BY user_id ASC
  BiddingEngine ..> IdempotencyKey : claimIdempotency / completeIdempotency
  ElixirAuctionServer --> AuctionService : gRPC PlaceBid & SettleAuction
```

---

## 2. UML State Machines

### 2A. Auction Lifecycle & Reserve Settlement

```mermaid
stateDiagram-v2
  [*] --> DRAFT : CreateAuction (manual draft)
  [*] --> SCHEDULED : starts_at in future
  [*] --> ACTIVE : starts_at <= NOW()

  SCHEDULED --> ACTIVE : starts_at reached
  ACTIVE --> ACTIVE : Valid Bid & anti-snipe window -> ends_at += extend_sec
  ACTIVE --> CANCELLED : Admin Cancel (no active bids / refunds)
  ACTIVE --> SETTLING : Timer fires at T=0 (ends_at <= NOW())

  SETTLING --> SETTLED : High bidder & reserve met (or nil reserve)
  SETTLING --> NO_BIDS : Zero bids OR current_price < reserve_price_cents (Escrow Released)

  SETTLED --> [*]
  NO_BIDS --> [*]
  CANCELLED --> [*]
```

### 2B. Transactional Outbox & Notification Delivery Lease Machine

```mermaid
stateDiagram-v2
  [*] --> PENDING : Written inside Bid / Settle ACID Tx

  PENDING --> PROCESSING : Claimed via UPDATE ... FOR UPDATE SKIP LOCKED (30s locked_until)
  PROCESSING --> PUBLISHED : Redis PubSub publish succeeded
  PROCESSING --> DELIVERED : Email SMTP / HTTPS Webhook 2xx succeeded
  PROCESSING --> PENDING : Outbox backoff retry (locked_until expired or failure)
  PROCESSING --> FAILED : Delivery attempt < max_attempts (next_attempt_at backoff, locked_until=NULL)
  FAILED --> PROCESSING : Re-claimed when next_attempt_at <= NOW()
  PROCESSING --> DEAD_LETTER : attempt_count >= max_attempts
  FAILED --> DEAD_LETTER : Exhausted retries

  PUBLISHED --> [*]
  DELIVERED --> [*]
  DEAD_LETTER --> [*]
```

---

## 3. UML Sequence Diagrams (Hardened Critical Flows)

### 3A. Single-Use WebSocket Authentication & Logout Session Revocation

```mermaid
sequenceDiagram
  autonumber
  actor User as "Browser / Bot Client"
  participant BFF as "apps/web BFF (/api/bff)"
  participant CoreHTTP as "core-go HTTP (:8080)"
  participant Redis as "Redis 7 (HMAC Ticket Key + PubSub)"
  participant Plug as "Elixir AuthWebSocketPlug"
  participant Socket as "Elixir UserSocket"
  participant CoreGRPC as "core-go gRPC VerifySession"

  User->>BFF: POST /api/bff/auth/ws-ticket (Cookie + X-CSRF-Token)
  BFF->>CoreHTTP: Forward POST /api/v1/auth/ws-ticket
  CoreHTTP->>Redis: SET bidpulse:ws_ticket:<HMAC-SHA256> TTL 30s
  CoreHTTP-->>User: 201 {ticket, expires_at}

  User->>Plug: WSS Connect (Sec-WebSocket-Protocol: bidpulse.v1, bidpulse-ticket.<t>)
  Plug->>Plug: Reject ?ws_ticket= (403); move ticket to private header x-bidpulse-ws-ticket
  Plug->>Socket: UserSocket.connect/3
  Socket->>CoreGRPC: gRPC VerifySession(ticket) with Bearer Token + mTLS
  CoreGRPC->>Redis: GETDEL bidpulse:ws_ticket:<HMAC-SHA256>
  Redis-->>CoreGRPC: Claims (user_id, role, display_name)
  CoreGRPC-->>Socket: Valid UserSession
  Socket-->>User: Connected (users_socket:<user_id>)

  Note over User,CoreHTTP: Later when user logs out
  User->>BFF: POST /api/bff/auth/logout
  BFF->>CoreHTTP: AuthService.Logout(session)
  CoreHTTP->>Redis: PUBLISH bidpulse:user:<user_id> {event_type: "session_revoked"}
  Redis-->>Socket: RedisSubscriber broadcasts "disconnect" on users_socket:<user_id>
  Socket-->>User: WebSocket forcibly closed
```

### 3B. Atomic Bid Placement, Checked Arithmetic & Anti-Sniping Sync

```mermaid
sequenceDiagram
  autonumber
  actor ClientA as "Bidder A"
  participant AucCh as "Elixir AuctionChannel"
  participant GenSrv as "Elixir AuctionServer"
  participant CoreGRPC as "core-go gRPC PlaceBid"
  participant PG as "PostgreSQL 16 (ACID Tx)"
  participant Relay as "Go OutboxRelay"
  participant Redis as "Redis PubSub"

  ClientA->>AucCh: WS push "place_bid" (amount_cents <= 10^12, idempotency_key)
  AucCh->>AucCh: Sliding RateLimiter check BEFORE payload decode
  AucCh->>CoreGRPC: gRPC PlaceBid(auction_id, bidder_id=A, amount_cents, key)
  CoreGRPC->>PG: claimIdempotency (INSERT ... ON CONFLICT + FOR UPDATE)
  CoreGRPC->>PG: SELECT auction FOR UPDATE; lock wallets ORDER BY user_id ASC FOR UPDATE
  Note over CoreGRPC,PG: Validate ACTIVE, ends_at > NOW(), CheckedAddInt64,<br/>Lock A escrow + Release Prev Bidder B + Double-entry wallet_ledger + outbox_events
  CoreGRPC->>PG: Update auction version++, ends_at (anti-snipe), completeIdempotency + NOTIFY outbox_wakeup
  PG-->>CoreGRPC: COMMIT OK
  CoreGRPC-->>AucCh: PlaceBidResponse (accepted=true, version, ends_at)
  AucCh-->>ClientA: WS ok reply

  PG-->>Relay: LISTEN wakeup -> claim batch
  Relay->>Redis: PUBLISH bidpulse:auction:<id> / bidpulse:lobby / bidpulse:user:<B>
  Relay->>PG: Async 4-worker pool dispatches Email & SSRF-Pinned Webhook
  Redis-->>GenSrv: RedisSubscriber routes event (UUID verified)
  GenSrv->>GenSrv: Guard incoming_version > snapshot.version; reschedule T-60s / T-0 timers
  GenSrv-->>AucCh: Broadcast "bid_accepted" (+ optional "auction_extended")
```

---

## 4. UML Deployment & Hardened Container Topology

![BidPulse C4 Level 4 Hardened Deployment](assets/c4-l4-deployment.svg)

```mermaid
flowchart TB
  HostLoop["Host Loopback 127.0.0.1 (:3000 Web, :4000 WS, :8080 HTTP, :8090 Bot Control, :9090 Prom)"]

  subgraph containers["Hardened Containers (SHA256 Pinned • cap_drop: ALL • no-new-privileges • read_only + tmpfs)"]
    WebC["bidpulse-web (node:24-alpine@sha256, 512m / 256 pids)"]
    ElixirC["bidpulse-realtime-elixir (OTP 27 / Elixir 1.18.3, 512m / 512 pids)"]
    CoreC["bidpulse-core-go (distroless nonroot, 512m / 256 pids)"]
    BotC["bidpulse-bot-fleet (distroless nonroot, 256m / 256 pids)"]
    PGC["bidpulse-postgres (postgres:16.16-alpine3.24@sha256, db_net only)"]
    RedisC["bidpulse-redis (redis:7-alpine@sha256, 0600 tmp conf, rpc_net only)"]
    PromC["bidpulse-prometheus (prom/prometheus:v2.54.1@sha256, obs_net only)"]
  end

  HostLoop --> WebC
  HostLoop --> ElixirC
  HostLoop --> CoreC
  HostLoop --> BotC
  HostLoop --> PromC

  WebC -->|"edge_net"| CoreC
  ElixirC -->|"rpc_net internal"| CoreC
  CoreC -->|"rpc_net internal"| RedisC
  RedisC -->|"rpc_net internal"| ElixirC
  CoreC -->|"db_net internal"| PGC
  PromC -->|"obs_net internal"| CoreC
  PromC -->|"obs_net internal"| ElixirC
  PromC -->|"obs_net internal"| BotC
```

---

## Navigation

- **Back to Overview:** [C4 & UML Documentation Home](README.md)
- **Previous Layer:** [C4 Level 3 — Component Architecture](03-components.md)
