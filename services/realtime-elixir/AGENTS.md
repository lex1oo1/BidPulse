# `services/realtime-elixir/` — Agent Governance & Service Architecture

## Role & Ownership
`services/realtime-elixir` is the **real-time WebSocket gateway and OTP state machine layer** for BidPulse.

### Owned Domains
1. **Phoenix WebSocket Gateway (`UserSocket`):** Authenticates socket upgrades using short-lived single-use WS tickets passed via initial socket connect params (`token` exchanged from `POST /api/v1/auth/ws-ticket`), verified synchronously via `core-go` gRPC `VerifySession`.
2. **Phoenix Channels:**
   - `auction:<auction_id>` (`AuctionChannel`): Joins active/scheduled auction rooms, pushes authoritative `auction_state` snapshot on join, tracks viewers via `Phoenix.Presence`, accepts `place_bid` commands, and broadcasts `bid_accepted`, `auction_extended`, and `auction_settled` events.
   - `lobby:auctions` (`LobbyChannel`): Broadcasts live auction price/status/bid-count summaries for the lobby list.
   - `user:<user_id>` (`UserChannel`): Strictly authenticated private user channel (`socket.assigns.user_id == user_id` required on `join/3`) delivering real-time `user_notification` payloads (`OUTBID`, `AUCTION_WON`, `AUCTION_LOST`, `AUCTION_ENDING_SOON`) across all active browser tabs/sessions.
3. **Per-Auction OTP Supervision Tree:**
   - `AuctionSupervisor` (`DynamicSupervisor`) + `AuctionRegistry` (`Registry`) + `AuctionServer` (`GenServer` per active auction).
   - Manages monotonic countdown timers, schedules T-60s `NotifyEndingSoon` gRPC call, and schedules T-0 `SettleAuction` gRPC call with exponential backoff retries.
4. **PubSub Bridge (`RedisSubscriber`):** Subscribes to Redis PubSub channels (`bidpulse:auction:*`, `bidpulse:lobby`, `bidpulse:user:*`) and fans out validated JSON payloads into `Phoenix.PubSub`.
5. **Observability:** Structured JSON `Logger` (with `trace_id`, `auction_id`, `user_id`), `/healthz`, `/readyz` (checks gRPC + Redis), and `/metrics` (`TelemetryMetricsPrometheus`).

## Architectural & Concurrency Invariants
- **NOT the Source of Truth:** Elixir NEVER mutates balances, validates escrow locally, or commits bids independently. Every `place_bid` MUST call `core-go` gRPC `PlaceBid` synchronously with a bounded timeout (`3s`) and pass through the client's `idempotency_key`.
- **No Unbounded Blocking in Channels:** Channel processes delegate gRPC calls cleanly and never block the `AuctionServer` GenServer mailbox across unrelated clients.
- **Monotonic Version Guard:** Every auction snapshot/event carries a `version` integer (`int64`). `AuctionServer` MUST ignore stale events where `incoming.version <= state.version` and update timers whenever `incoming.ends_at` advances.
- **Authoritative Clock Math:** Countdown timers MUST compute remaining milliseconds against `ends_at - DateTime.utc_now()` (re-synchronized against `server_time` from `core-go`) rather than decrementing tick counters.
- **Crash Recovery:** On `AuctionServer` init or restart under `AuctionSupervisor`, hydrate state immediately via `core-go` gRPC `GetAuctionState`. On startup, `AuctionBootLoader` queries `ListActiveAuctions` to warm supervision trees for all active auctions.

## Local Commands (Active from Level 3+)
- `mix format --check-formatted`
- `mix credo --strict`
- `mix dialyzer`
- `mix test`

## Forbidden Boundaries
- **DO NOT** connect directly to PostgreSQL or add `ecto_sql` / `postgrex` dependencies.
- **DO NOT** import or copy internal files from `services/core-go`, `services/bot-fleet`, or `apps/web` — align strictly with `contracts/proto/bidpulse/v1/` and `contracts/schemas/ws/v1/`.
- **DO NOT** trust a client-supplied `user_id` on `user:<user_id>` join without verifying `socket.assigns.user_id == requested_user_id`.
