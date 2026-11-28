# C4 Level 2 — Container Architecture & Trust Zones

**Audience:** Architects, Backend/Frontend Engineers, DevSecOps.  
**Goal:** Detail every deployable runtime unit, storage engine, contract boundary, Docker network segment, and transport protocol.

![BidPulse C4 Level 2 Container Diagram](assets/c4-l2-containers.svg)

---

## Mermaid Container & Trust-Zone Diagram

```mermaid
flowchart TB
  Browser["Browser Client (UI + Session Cookie + In-Memory CSRF)"]

  subgraph edgeZone["Zone: edge_net (Host Loopback 127.0.0.1)"]
    Web["apps/web (Next.js 15 UI + BFF Proxy :3000)"]
    Elixir["services/realtime-elixir (Elixir 1.18 / OTP 27 WebSocket Gateway :4000)"]
    Bots["services/bot-fleet (Go Bot Orchestrator :8090 / Metrics :9102)"]
  end

  subgraph rpcZone["Zone: rpc_net (internal: true)"]
    CoreGo["services/core-go (Go Core API :8080 / gRPC :9090 / Metrics :9100)"]
    Redis["Redis 7 (PubSub + Hashed WS Tickets :6379)"]
  end

  subgraph dbZone["Zone: db_net (internal: true)"]
    Postgres["PostgreSQL 16 (ACID Store & Outbox :5432)"]
    Migrate["migrate (SQL Schema Init 000001..000009)"]
    Mailpit["Mailpit / SMTP Relay (:1025 / :8025)"]
  end

  subgraph obsZone["Zone: obs_net & External Egress"]
    Prom["Prometheus v2.54.1 (:9090)"]
    WebhookExt["External HTTPS Webhooks (:443)"]
  end

  Browser -->|"HTTPS (Same-Origin BFF)"| Web
  Browser -->|"WSS (Subprotocol bidpulse-ticket)"| Elixir

  Web -->|"Internal REST (/api/v1/*)"| CoreGo
  Bots -->|"Public REST Auth/Auctions"| CoreGo
  Bots -->|"Public WSS Channels"| Elixir
  CoreGo -->|"Control Bearer REST (/internal/demo/*)"| Bots

  Elixir -->|"gRPC (mTLS + Bearer Token :9090)"| CoreGo
  CoreGo -->|"GETDEL HMAC WS Tickets + Outbox PUBLISH"| Redis
  Redis -->|"Redix.PubSub (auction:*, lobby, user:*)"| Elixir

  CoreGo -->|"pgx/v5 Parameterized SQL + LISTEN/NOTIFY"| Postgres
  Migrate -->|"Migration Runner (PG* + psql getenv)"| Postgres
  CoreGo -->|"Context-Bounded SMTP"| Mailpit
  CoreGo -->|"SSRF-Pinned HTTPS + HMAC-SHA256"| WebhookExt

  Prom -->|"Scrape :9100 / :9102 / :4000 (obs_net)"| CoreGo
  Prom -->|"Scrape Metrics"| Elixir
  Prom -->|"Scrape Metrics"| Bots
```

---

## Container Inventory & Boundary Contracts

| Container / Unit | Tech Stack & Digest Pin | Ports & Network Zones | Primary Responsibility | Strict Isolation Rules |
| :--- | :--- | :--- | :--- | :--- |
| **`apps/web`** | TypeScript, Next.js 15.5.29, React 19 (`node:24-alpine`) | `:3000` on `edge_net` | SSR/React Auction UI, CSP nonce middleware, same-origin BFF proxy, Server Component guards (`/admin`, `/wallet`) | Never connects to PostgreSQL, Redis, or gRPC directly; zero tokens in `localStorage`/`sessionStorage` |
| **`services/realtime-elixir`** | Elixir 1.18.3, OTP 27.3.4, Phoenix + Bandit (`alpine:3.21.10`) | `:4000` on `edge_net`, `rpc_net`, `obs_net` | WebSocket authentication, Phoenix Channels & Presence, per-auction `GenServer` timers (`T-60s`, `T-0`), `BootLoader` recovery | Never imports `Ecto`/SQL or mutates balances locally; every bid waits for `core-go` gRPC confirmation |
| **`services/core-go`** | Go 1.26 (`distroless/static-debian12:nonroot`) | `:8080` HTTP (`edge_net`), `:9090` gRPC (`rpc_net` only), `:9100` metrics (`obs_net`), DB (`db_net`) | Authoritative domain logic, Argon2id auth, double-entry escrow, anti-sniping math, transactional outbox + delivery workers | **Sole service permitted on PostgreSQL (`db_net`)**; gRPC `:9090` is never published on the host |
| **`services/bot-fleet`** | Go 1.24 (`distroless/static-debian12:nonroot`) | `:8090` Control (`edge_net`), `:9102` metrics (`obs_net`) | Demo Mode orchestrator seeding auctions and simulating realistic bidders (`Aggressive`, `Sniper`, `Conservative`) | Zero `core-go` imports, zero gRPC/Redis/DB access; enforced via `infra/scripts/check-isolation.sh` |
| **`PostgreSQL 16`** | `postgres:16.16-alpine3.24` (`bidpulse_app` role) | `:5432` on `db_net` | Primary ACID store, `wallet_ledger` double-entry + `CHECK` constraints, append-only triggers on `audit_logs` & ledger, `outbox_events` | Production requires mTLS; runtime `bidpulse_app` holds no DDL or `DELETE` privileges on ledger/audits |
| **`Redis 7`** | `redis:7-alpine` | `:6379` on `rpc_net` | Ephemeral HMAC-hashed WS tickets (`GETDEL` single-use) and `auction:*` / `lobby` / `user:*` PubSub fan-out | Password written to `0600 /tmp/redis.conf` from env (hidden from argv/`/proc`); TLS enforced in prod |
| **`contracts/`** | Buf Protobuf v1, JSON Schema 2020-12, OpenAPI 3.1 | Build-time shared contracts (`contracts/gen/{go,elixir}`) | Canonical source of truth for gRPC `AuctionService`, WS v1 envelopes, and REST v1 schemas | Contracts updated & linted before consumer/producer edits (`make contracts-lint`) |

---

## Navigation

- **Zoom out:** [C4 Level 1 — System Context](01-system-context.md)
- **Zoom in:** [C4 Level 3 — Component Architecture](03-components.md)
