# C4 Level 3 — Component Architecture (Per-Service Internals)

**Audience:** Service Engineers & Security Reviewers.  
**Goal:** Document the internal clean-architecture packages, OTP supervision trees, middleware guards, and hardened security primitives inside each container.

![BidPulse C4 Level 3 Component Architecture](assets/c4-l3-components.svg)

---

## 1. `services/core-go` — Transactional Core Components

`services/core-go` separates HTTP/gRPC transport adapters from pure domain math, security primitives, application services, decoupled background outbox workers, and PostgreSQL/in-memory repositories.

```mermaid
flowchart TB
  subgraph transport["Transport Layer (No /metrics on Public Router)"]
    HTTP["HTTP Router & Middleware (TrustedProxy XFF, 10k RateLimiter, Regex Request-ID, r.Pattern Metrics, No Redirect botHTTPClient)"]
    GRPC["gRPC AuctionService Server (mTLS + Constant-Time Bearer Auth Interceptor)"]
    MetricsHTTP["Isolated Metrics Server (:9100 GET /metrics)"]
  end

  subgraph appDomain["Application Services & Domain Rules"]
    AuthSvc["AuthService (Timing-Safe Login, Logout Session Revoker, Runes/Email Bounds)"]
    AucSvc["AuctionService (Create, Cancel, PlaceBid, SettleAuction, NotifyEndingSoon)"]
    WalletSvc["WalletService & AuditService & NotificationService"]
    Domain["Domain Logic (MaxAmountCents 10^12, CheckedAddInt64, EvaluateAntiSniping)"]
  end

  subgraph secWorkers["Security & Async Workers"]
    Security["Security Primitives (Argon2id Semaphore & Cost Bounds, HMAC WS Ticket Keys, AES-256-GCM Webhooks)"]
    RelayPubSub["OutboxRelay PubSub Loop (LISTEN outbox_wakeup -> Redis PUBLISH)"]
    RelayExt["OutboxRelay 4-Worker Pool (Context SMTP Dialer + SSRF-Pinned Webhook Client)"]
  end

  subgraph repoLayer["Persistence Layer"]
    PGRepo["postgres Store (pgx/v5, claimIdempotency ON CONFLICT, Sorted Wallet Locks, Reserve Release, 30s Delivery Leases)"]
    MemRepo["memory Store (Thread-Safe Behavioral Parity for Fast Race Tests)"]
  end

  HTTP --> AuthSvc
  HTTP --> AucSvc
  HTTP --> WalletSvc
  GRPC --> AucSvc
  GRPC --> AuthSvc
  AuthSvc --> Security
  AuthSvc --> Domain
  AucSvc --> Domain
  WalletSvc --> Domain
  AuthSvc --> PGRepo
  AucSvc --> PGRepo
  WalletSvc --> PGRepo
  PGRepo --> MemRepo
  RelayPubSub --> PGRepo
  RelayExt --> PGRepo
  RelayExt --> Security
```

### Key Hardened Responsibilities in `core-go`
- **Transport (`internal/transport/http`, `grpc`):**
  - Removes `/metrics` from the public HTTP router (isolated strictly on `:9100` `metricsServer` with HTTP timeouts).
  - Parses `X-Forwarded-For` right-to-left only when the immediate TCP peer belongs to `TRUSTED_PROXY_CIDRS`; caps in-memory `RateLimiter` maps at 10,000 keys; validates `X-Request-ID`/`X-Trace-ID` against `^[A-Za-z0-9._-]{1,64}$`.
  - Labels HTTP metrics by matched `r.Pattern` (`"unmatched"` fallback) to prevent Prometheus label-cardinality memory exhaustion.
  - Enforces gRPC mTLS and constant-time Bearer token verification in `authInterceptor`.
- **Security (`internal/security`) & Observability (`internal/observability`):**
  - Bounds concurrent Argon2id hashes via `argonSem` and enforces safe parameter limits (`timeCost 1..10`, `threads 1..16`, `memory <= 512 MiB`, `keyLen 16..128`) during password verification.
  - Keys `RedisWSTicketStore` using `HMAC-SHA256("ws_ticket:" + ticket, SessionHashPepper)` and sweeps expired tickets on `MemoryWSTicketStore.Issue`.
  - Scrubs sensitive attributes (`grpc_auth_token`, credentialed URLs, `?ws_ticket=`/`token=`/`password=`/`secret=`) in `slog` logs.
- **Services & Repositories (`internal/service`, `internal/repository/postgres`):**
  - Runs `Argon2id` verification before `!user.IsActive || user.DeletedAt != nil` status rejection in `Login` to eliminate inactive-account timing oracles, and publishes `session_revoked` to `bidpulse:user:<id>` on `Logout`.
  - Uses atomic `claimIdempotency` (`INSERT ... ON CONFLICT DO NOTHING` + `FOR UPDATE`) across `PlaceBidTx`, `Create`, and `Deposit`, completing records on rejected bid outcomes and scoping deposit ledger keys.
  - Splits `OutboxRelay` into two independent loops so blocking SMTP/tarpitting webhooks cannot stall real-time Redis PubSub broadcasts.

---

## 2. `services/realtime-elixir` — OTP Supervision & Channel Components

```mermaid
flowchart TB
  subgraph otpSup["OTP Supervision Tree (RealtimeElixir.Application)"]
    Telemetry["Observability.Telemetry (Prometheus Registry without :auction_id Tag)"]
    PubSub["Phoenix.PubSub (bidpulse_pubsub)"]
    Presence["RealtimeElixirWeb.Presence"]
    Limiter["RateLimiter (Sliding Window ETS, Fail-Closed false)"]
    GRPCConn["GRPCConnection (Mint Adapter + mTLS + Bearer)"]
    Registry["AuctionRegistry (Unique AuctionServer Lookup)"]
    Sup["AuctionSupervisor (DynamicSupervisor with max_children Cap)"]
    Sub["RedisSubscriber (UUID Check, Map Check, session_revoked Disconnect)"]
    Endpoint["Bandit Endpoint (AuthWebSocketPlug, Normalized check_origin, HSTS)"]
    Boot["BootLoader (Hydrates Active Auctions & Settles Past-Due)"]
  end

  subgraph wsLayer["WebSocket & HTTP Interface"]
    UserSock["UserSocket (x-bidpulse-ws-ticket from connect_info, Rejects ?ws_ticket)"]
    AuctionCh["AuctionChannel (auction:uuid, Pre-Validation Rate Limit, MaxAmountCents 10^12)"]
    LobbyCh["LobbyChannel (lobby:auctions)"]
    UserCh["UserChannel (user:id Strict Socket Ownership)"]
    HealthCtrl["HealthController (ETS-Cached /readyz, Bearer-Guarded /metrics)"]
  end

  Endpoint --> UserSock
  UserSock --> AuctionCh
  UserSock --> LobbyCh
  UserSock --> UserCh
  AuctionCh --> Limiter
  AuctionCh --> GRPCConn
  AuctionCh --> Sup
  Sup --> Registry
  Sub --> Sup
  Sub --> PubSub
  PubSub --> Endpoint
  Boot --> GRPCConn
  Boot --> Sup
  Endpoint --> HealthCtrl
  HealthCtrl --> Telemetry
```

### Key Hardened Responsibilities in `realtime-elixir`
- **Origin & Header Hardening:** Production boot (`runtime.exs`) raises if `ALLOWED_ORIGINS` is empty; `Endpoint.check_origin?/1` defaults to `[]` (fail-closed) and normalizes lowercase + default ports (`80`/`443`). Router sets CSP, `X-Frame-Options: DENY`, `no-store`, and `Strict-Transport-Security` when `:enable_hsts` is enabled.
- **Channel & Process Bounds:** `AuthWebSocketPlug` extracts `bidpulse-ticket.<ticket>` from `sec-websocket-protocol` into `x-bidpulse-ws-ticket` and rejects `?ws_ticket=` query strings with `403`. `AuctionChannel` enforces sliding-window rate limits before payload parsing and caps `amount_cents <= 1_000_000_000_000`.
- **PubSub & Logging Hygiene:** `RedisSubscriber` checks `@uuid_regex` / `@safe_id_regex`, map envelopes, and `is_integer(incoming_version)` in `AuctionServer`; handles `"session_revoked"` by broadcasting `"disconnect"` to `"users_socket:<user_id>"`. `JsonFormatter` recursively scrubs `@scrubbed_keys` inside `{:report, report}` OTP crash tuples and truncates safely on UTF-8 boundaries.

---

## 3. `apps/web` — Frontend, BFF & Server Components

```mermaid
flowchart TB
  Middleware["middleware.ts (16B CSPRNG Nonce on Req+Resp CSP, Zero wss: Wildcard, form-action self, Prod HSTS)"]
  SSRGuards["SSR Guards (server-auth.ts -> core-go /api/v1/auth/me for /admin & /wallet)"]
  BFFRoute["/api/bff/[...path] (bff.ts Regex Segments, buildSafeCoreUrl Origin Check, 1MiB/5MiB Bounds, 15s AbortTimeout, JSON CT Allow-List)"]
  Contexts["AuthContext (SessionUser strips csrf_token) & NotificationContext"]
  Clients["api-client.ts (Sanitized Fallback Errors, X-CSRF-Token) & phoenix-socket.ts (Subprotocol Ticket Handshake)"]
  Views["App Views (AuctionLobby, AuctionRoom, WalletView, AdminPanel, NotificationCenter)"]

  Middleware --> SSRGuards
  Middleware --> BFFRoute
  SSRGuards --> Views
  Views --> Contexts
  Contexts --> Clients
  Clients -->|"Same-Origin Fetch"| BFFRoute
```

---

## 4. `services/bot-fleet` — Demo & Load Simulation Components

```mermaid
flowchart TB
  Ctrl["ControlServer (:8090 Constant-Time Bearer Auth, Security Headers, Sanitized Start Errors, No /metrics)"]
  MetricsBF["Metrics Server (:9102 Isolated Registry)"]
  Orch["Orchestrator (Bounded 1-20 Auctions / 1-100 Bots, Per-Bot HMAC Passwords, checked rand.Read)"]
  Strat["Strategies (Aggressive, Sniper, Conservative)"]
  NetClients["RESTClient (No Redirects, url.PathEscape, Prod HTTPS) & PhoenixClient (1MiB SetReadLimit, 60s Read/Pong Deadline)"]

  Ctrl --> Orch
  Orch --> Strat
  Orch --> NetClients
  Orch --> MetricsBF
```

---

## Navigation

- **Zoom out:** [C4 Level 2 — Container Architecture](02-containers.md)
- **Zoom in:** [C4 Level 4 — Code, UML & Deployment](04-code-and-uml.md)
