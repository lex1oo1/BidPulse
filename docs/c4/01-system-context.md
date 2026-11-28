# C4 Level 1 — System Context (Bird's-Eye View)

**Audience:** Everyone (Product, Engineering, Security, Operations).  
**Goal:** Establish BidPulse's external actors, trust perimeter, core responsibilities, and external integrations without exposing internal container details.

![BidPulse C4 Level 1 System Context](assets/c4-l1-context.svg)

---

## Mermaid System Context Diagram

```mermaid
flowchart TB
  Bidder["Bidder / Seller (Browser User)"]
  Admin["Platform Administrator (RBAC Admin)"]
  Bots["Automated Bot Fleet (Demo & Load Client)"]

  BidPulse["BidPulse Platform (Real-Time English Auction System)"]

  SMTP["SMTP Server / Mailpit (Outbound Transactional Email)"]
  Webhooks["External Webhook Receivers (User-Configured HTTPS Targets)"]
  Prom["Prometheus Scraper (Internal Observability Consumer)"]

  Bidder -->|"HTTPS Cookie + CSRF & WSS Single-Use Ticket"| BidPulse
  Admin -->|"HTTPS Admin Routes + Same-Origin BFF"| BidPulse
  Bots -->|"Public HTTPS REST & WSS v2 + Control Bearer API"| BidPulse

  BidPulse -->|"Context-Bounded SMTP (:1025)"| SMTP
  BidPulse -->|"SSRF-Pinned HTTPS (:443) + X-BidPulse-Signature-256"| Webhooks
  Prom -->|"GET /metrics (Isolated Internal Network)"| BidPulse
```

---

## Actors & Integrated Systems

| Entity | Classification | Trust Level | Primary Interactions | Security / Protocol Controls |
| :--- | :--- | :--- | :--- | :--- |
| **Bidder / Seller** | Human Persona | Untrusted Internet Edge | Registers/logs in, browses auctions, places real-time bids, inspects wallet/escrow ledger, manages notifications | `__Host-bidpulse_session` (`HttpOnly`, `Secure`, `SameSite=Lax`), synchronized `X-CSRF-Token`, single-use opaque WebSocket ticket via `bidpulse-ticket.<ticket>` subprotocol |
| **Platform Administrator** | Human Persona (`role=admin`) | Authenticated Privileged User | Creates/cancels auctions, deposits wallet funds, inspects audit logs, starts/stops Demo Mode | Server-side SSR session/role verification in `/admin`, per-endpoint RBAC checks in `core-go`, immutable append-only `audit_logs` |
| **Bot Fleet Simulator** | Software System (`bot-fleet`) | Isolated Untrusted Edge Client | Seeds demo auctions via admin REST, registers bots with per-bot HMAC passwords, bids over public Phoenix Channels | Constant-time Bearer token on internal control API; zero database, Redis, or gRPC access; HTTPS/WSS required in `production` |
| **SMTP Relay / Mailpit** | External System | Outbound Infrastructure | Sends transactional emails for `OUTBID`, `AUCTION_ENDING_SOON`, `AUCTION_WON`, and `AUCTION_LOST` | Decoupled 4-worker async pool with context deadlines (`net.Dialer.DialContext`); credential scrubbing on error persistence |
| **External Webhooks** | External System | Untrusted Third-Party HTTPS Target | Receives signed JSON notifications at user-configured endpoints | Single-resolution DNS dialer pinning public IPs on port `443` only (blocks loopback/RFC1918/CGNAT/link-local/NAT64), redirects disabled, AES-256-GCM encrypted HMAC secrets |
| **Prometheus Telemetry** | Observability System | Internal `obs_net` Scraper | Collects bounded health, latency, auction, and outbox metrics | Isolated metrics ports (`core-go :9100`, `bot-fleet :9102`), Bearer token auth option on `realtime-elixir /metrics`, bounded route/metric label cardinality |

---

## Next Level

- **Zoom in:** [C4 Level 2 — Container Architecture](02-containers.md)
