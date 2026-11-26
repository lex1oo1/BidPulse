# `services/bot-fleet/` — Agent Governance & Service Architecture

## Role & Ownership
`services/bot-fleet` is an **isolated load-testing and Demo Mode bot orchestrator** written in Go. Every simulated bot behaves strictly like an external end-user connecting over public HTTP and WebSocket interfaces.

### Owned Domains
1. **Scenario Orchestrator:** Manages Demo Mode simulation runs (`StartDemo`, `StopDemo`, `GetDemoStatus`) with bounded concurrency, clean context cancellation, and graceful shutdown.
2. **Public API & Phoenix Socket Client:** Authenticates bot accounts via `POST /api/v1/auth/login` (using cookie jar + CSRF token), fetches single-use WS tickets via `POST /api/v1/auth/ws-ticket`, connects to Phoenix WebSocket `/socket/websocket`, joins `auction:<id>` and `user:<bot_user_id>`, and sends `place_bid` events with unique UUID `idempotency_key`s.
3. **Bot Personalities & Rate Guardrails:** Implements distinct bidding behaviors (e.g., `steady`, `aggressive`, `anti_snipe_tester`) with strict per-bot rate limits, max bid caps, and exponential backoff on reconnect.
4. **Control Plane & Observability:** Authenticated internal control HTTP endpoint (secured by shared HMAC/bearer service token from environment — never hardcoded) for Admin Demo Mode triggers, plus `/healthz`, `/readyz`, `/metrics`, and `slog` JSON logging.

## Service Invariants
- **External Client Parity:** Bots MUST go through the exact same HTTP auth, WS ticket exchange, Phoenix Channel join, and `place_bid` validation path as real browsers.
- **Idempotency Compliance:** Every bot bid attempt generates a fresh UUIDv4 `idempotency_key` (retried with the *same* key only on network ambiguity, never reused across distinct bids).
- **Bounded Resource Usage:** Enforce hard caps on concurrent bot goroutines, bids-per-second, and maximum simulation duration so Demo Mode cannot exhaust local CPU/DB resources.
- **Payload Conformance:** All WebSocket frames sent/received MUST conform strictly to `contracts/schemas/ws/v1/`.

## Local Commands (Active from Level 4+)
- `go test -race -v ./...`
- `go vet ./...`
- `golangci-lint run ./...`

## Forbidden Boundaries
- **DO NOT** import ANY package from `services/core-go` (including `pkg/`, `internal/`, or domain structs).
- **DO NOT** connect to PostgreSQL, Redis, or `core-go` gRPC directly.
- **DO NOT** bypass authentication or forge session cookies.
- **DO NOT** hardcode bot passwords or control-plane tokens in source code; read them exclusively from environment configuration.
