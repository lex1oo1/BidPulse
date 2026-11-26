# ADR-001: Polyglot Architecture (Go Core + Elixir/OTP Realtime)

- **Status:** Accepted
- **Date:** 2026-11-26
- **Deciders:** BidPulse Architecture Team

## Context
BidPulse requires two distinct operational strengths simultaneously:
1. **Strict transactional consistency & financial integrity** for user wallets, escrow locking/releasing, idempotency enforcement, anti-sniping deadline math, audit history, and reliable notification persistence.
2. **Massive soft-real-time concurrency** for thousands of simultaneous WebSocket connections, per-auction countdown state machines, presence tracking, and low-latency multi-channel fan-out (`auction:<id>`, `lobby:auctions`, `user:<user_id>`).

Additionally, the platform requires an isolated Demo Mode / load generator (`bot-fleet`) that exercises the exact same public API surface as real browser clients (`apps/web`).

## Decision
We adopt an **isolated polyglot microservices monorepo** with strict contract-first boundaries:

1. **`services/core-go` (Go) as the Transactional Source of Truth:**
   - Owns PostgreSQL exclusively, exposing gRPC (`AuctionService`) for internal commands from Elixir and REST HTTP for `apps/web` BFF and `bot-fleet`.
   - Uses pessimistic row-level locking (`SELECT ... FOR UPDATE`) with deterministic ascending `user_id` wallet lock ordering, double-entry `wallet_ledger` rows, and persistent `idempotency_keys`.
2. **`services/realtime-elixir` (Elixir / Phoenix + OTP) as the Real-Time Gateway:**
   - Hosts Phoenix Channels (`auction:<id>`, `lobby:auctions`, `user:<user_id>`), Phoenix Presence, and a `DynamicSupervisor` managing one `AuctionServer` `GenServer` per active auction.
   - Delegates all state mutations synchronously to `core-go` via gRPC and fans out committed updates received via Redis PubSub.
3. **PostgreSQL Transactional Outbox + Redis PubSub (over adding NATS as a separate broker):**
   - `core-go` writes `outbox_events` inside the same SQL transaction as bids/settlements and wakes an outbox relay worker via `LISTEN/NOTIFY` + `FOR UPDATE SKIP LOCKED`.
   - The relay publishes committed events to Redis PubSub (already required for distributed locks and rate limiting) and schedules external Email/Webhook deliveries via `notification_deliveries`.
   - The broker interface in `core-go` and `realtime-elixir` remains abstracted behind a clean pub/sub adapter so NATS JetStream can replace Redis PubSub later without changing domain or contract schemas.
4. **Isolated `services/bot-fleet` (Go) as External Public API Clients:**
   - Zero internal Go module imports from `core-go`; bots log in over HTTPS, exchange single-use WebSocket tickets, join Phoenix channels, and submit bids identically to browsers.
5. **Cookie-Based BFF (`apps/web`) + Single-Use WebSocket Tickets:**
   - Browser sessions use `__Host-` `HttpOnly`, `Secure`, `SameSite=Lax` cookies plus CSRF tokens instead of `localStorage` JWTs. WebSockets authenticate via 30s single-use opaque tickets.

## Consequences

### Positive
- **Zero Split-Brain Money Bugs:** Financial state transitions happen solely inside PostgreSQL ACID transactions; Elixir crashes never lose bids or corrupt escrow.
- **Idiomatic OTP Concurrency:** Each auction runs in an isolated lightweight `GenServer` with supervision recovery and built-in Phoenix Presence.
- **No Dual-Write Anomalies:** The Transactional Outbox guarantees that rolled-back transactions never trigger ghost broadcasts or `OUTBID` emails.
- **Reduced Operational Footprint:** Reusing Redis 7 for PubSub, rate limiting, and single-use WS tickets avoids operating a separate NATS cluster during initial deployment while keeping the transport contract-driven.
- **True Load Realism:** Because `bot-fleet` communicates only over public HTTP/WebSocket APIs, Demo Mode continuously exercises authentication, rate limiting, gRPC validation, DB locking, and WebSocket fan-out end-to-end.

### Trade-offs & Mitigations
- **Two backend runtimes (Go + Elixir):** Mitigated by strict `contracts/` definitions (Protobuf + JSON Schema + OpenAPI), automated isolation guards (`infra/scripts/check-isolation.sh`), and per-service `AGENTS.md` guides.
- **Redis PubSub is at-most-once on wire:** Mitigated by storing durable source events in PostgreSQL `outbox_events`, carrying monotonic `version` numbers on all auction events, and having `AuctionServer` resynchronize from `core-go` `GetAuctionState` upon reconnect or startup.

## Alternatives Considered
1. **Pure Go Monolith with Gorilla/nhooyr WebSockets:** Simpler deployment, but requires manually re-implementing supervision trees, distributed presence, and channel fan-out semantics that Phoenix/OTP provides natively.
2. **Pure Elixir + Ecto:** Strong real-time ergonomics, but separating the Go transactional core demonstrates strict polyglot service boundaries, gRPC contract discipline, and high-throughput typed systems isolation.
3. **Kafka / NATS alongside Redis:** Adds operational complexity and memory overhead when PostgreSQL `outbox_events` + `LISTEN/NOTIFY` already guarantees durability and ordering before Redis fan-out.
