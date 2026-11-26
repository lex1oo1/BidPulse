# `services/realtime-elixir/` — Agent Governance & Service Architecture

## Role & Ownership
`services/realtime-elixir` is the **real-time WebSocket gateway and OTP state machine layer** for BidPulse.

### Module & Supervision Architecture
- `lib/realtime_elixir/application.ex` — OTP supervision tree: Telemetry -> `Phoenix.PubSub` -> `Presence` -> `RateLimiter` -> `GRPCConnection` -> `AuctionRegistry` -> `AuctionSupervisor` -> `RedisSubscriber` -> `Endpoint` -> `BootLoader`.
- `lib/realtime_elixir/core_client.ex` & `core_client/grpc_client.ex` — `CoreClient` behaviour + `GRPCClient` consuming generated Protobuf/gRPC stubs from `contracts/gen/elixir/` (`Bidpulse.V1.AuctionService.Stub`) over `GRPC.Client.Adapters.Mint` with bounded 3s timeouts.
- `lib/realtime_elixir/auctions/` — `AuctionRegistry` (`Registry`), `AuctionSupervisor` (`DynamicSupervisor`), `AuctionServer` (`GenServer`, `:transient` restart with `handle_continue(:hydrate)` crash recovery, T-60s `NotifyEndingSoon`, T-0 `SettleAuction` with exponential backoff, anti-sniping timer rescheduling, monotonic `version` guard), and `BootLoader`.
- `lib/realtime_elixir/pubsub/redis_subscriber.ex` — `Redix.PubSub` subscriber (`bidpulse:auction:*`, `bidpulse:lobby`, `bidpulse:user:*`) routing JSON envelopes into `AuctionServer` and `Phoenix.PubSub`.
- `lib/realtime_elixir/rate_limiter.ex` — ETS sliding-window rate limiter with periodic stale-bucket sweeps.
- `lib/realtime_elixir/observability/` — `JsonFormatter` (`:logger` JSON with secret scrubbing) and `Telemetry` (`TelemetryMetricsPrometheus.Core`).
- `lib/realtime_elixir_web/` — `UserSocket` (single-use `ws_ticket` auth), `AuctionChannel` (`auction:<id>` + `Presence`), `LobbyChannel` (`lobby:auctions`), `UserChannel` (`user:<user_id>` strict ownership), `HealthController` (`/healthz`, `/readyz`, `/metrics`), `Router`, and `Endpoint` (`Bandit.PhoenixAdapter`).

## Architectural & Concurrency Invariants
- **NOT the Source of Truth:** Elixir NEVER mutates balances, validates escrow locally, or commits bids independently. Every `place_bid` delegates synchronously to `core-go` gRPC `PlaceBid` (`3s` timeout) with the client's `idempotency_key`.
- **Non-Blocking Channels:** `AuctionChannel` calls `CoreClient.place_bid/2` directly from the channel process so `AuctionServer` mailboxes never stall on gRPC network I/O.
- **Monotonic Version Guard:** `AuctionServer` ignores stale events where `incoming.version <= state.version` and cancels/reschedules T-60s and T-0 timers whenever `ends_at` extends.
- **Authoritative Clock Math:** Countdown timers compute remaining milliseconds via `max(0, DateTime.diff(ends_at, DateTime.utc_now(), :millisecond))`.
- **Crash Recovery:** On `AuctionServer` restart under `AuctionSupervisor`, `handle_continue(:hydrate, state)` fetches the latest authoritative snapshot from `core-go` `GetAuctionState`.

## Build, Lint & Test Commands
- **Fetch Dependencies:** `cd services/realtime-elixir && mix deps.get`
- **Compile (strict):** `cd services/realtime-elixir && mix compile --warnings-as-errors`
- **Format Check:** `cd services/realtime-elixir && mix format --check-formatted`
- **Static Analysis:** `cd services/realtime-elixir && mix credo --strict`
- **Run ExUnit Tests:** `cd services/realtime-elixir && mix test`
- **Docker Build (repo root context):** `docker build -f services/realtime-elixir/Dockerfile -t bidpulse/realtime-elixir:local .`

## Forbidden Boundaries
- **DO NOT** connect directly to PostgreSQL or add `:ecto`, `:ecto_sql`, or `:postgrex` dependencies.
- **DO NOT** import or copy internal files from `services/core-go`, `services/bot-fleet`, or `apps/web` — align strictly with `contracts/gen/elixir/` and `contracts/schemas/ws/v1/`.
- **DO NOT** trust a client-supplied `user_id` on `user:<user_id>` join without verifying `socket.assigns.user_id == requested_user_id`.
- **DO NOT** bind local/test endpoints to `{0, 0, 0, 0}` or hardcode `SECRET_KEY_BASE` in `:prod`.
