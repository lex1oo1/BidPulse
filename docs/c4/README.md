# BidPulse Architecture Documentation (C4 + UML)

This directory documents BidPulse using the **C4 hierarchical model** (zooming progressively from Level 1 System Context down to Level 4 Code, UML State/Sequence/Class models, and Hardened Deployment) aligned with the current polyglot microservices architecture and post-audit security controls.

---

## Navigation Hierarchy (Bird's-Eye to Detailed)

| Layer | Document | Scope & Questions Answered | Visual Diagram |
| :--- | :--- | :--- | :--- |
| **L1 — System Context** | [01-system-context.md](01-system-context.md) | Who uses BidPulse and what external systems does it integrate with? | [c4-l1-context.svg](assets/c4-l1-context.svg) |
| **L2 — Containers** | [02-containers.md](02-containers.md) | What runnable services/data stores exist, what protocols connect them, and how are networks segmented? | [c4-l2-containers.svg](assets/c4-l2-containers.svg) |
| **L3 — Components** | [03-components.md](03-components.md) | What internal modules, OTP processes, and security guards live inside each service? | [c4-l3-components.svg](assets/c4-l3-components.svg) |
| **L4 — Code & UML** | [04-code-and-uml.md](04-code-and-uml.md) | How do domain models, PostgreSQL row locks, Outbox leases, WebSocket auth, and hardened containers execute? | [c4-l4-deployment.svg](assets/c4-l4-deployment.svg) |

---

## Companion Architecture References

- **End-to-End Flows & Observability Baseline:** [architecture.md](../architecture.md)
- **PostgreSQL Schema, Indexes & Escrow Proof:** [data-model.md](../data-model.md)
- **Architectural Decision Record:** [001-polyglot-architecture.md](../adr/001-polyglot-architecture.md)
- **Service Isolation & Governance:** [`AGENTS.md`](../../AGENTS.md) and [`infra/scripts/check-isolation.sh`](../../infra/scripts/check-isolation.sh)

---

## Diagram Conventions

- **Dual Rendering:** Each C4 layer embeds a static **zero-script SVG diagram** (`docs/c4/assets/*.svg`) for instant portable rendering alongside **editable Mermaid source diagrams** (`flowchart`, `sequenceDiagram`, `stateDiagram-v2`, `classDiagram`) that render natively in GitHub and compatible IDEs.
- **Architectural Boundaries Reflected:**
  1. `services/core-go` is the **sole owner of PostgreSQL** (`db_net`, least-privilege `bidpulse_app` role).
  2. `services/realtime-elixir` holds live countdown timers (`T-60s`, `T-0`) and Phoenix Presence in OTP, delegating every monetary state mutation synchronously to `core-go` via authenticated/mTLS gRPC.
  3. `apps/web` and `services/bot-fleet` act purely as HTTP/WebSocket edge clients with zero direct database, Redis, or gRPC access.

---

## Serving Locally & Security Assessment

You can browse this entire documentation tree locally with:

```bash
python3 infra/scripts/serve-docs.py --host 127.0.0.1 --port 8088
```

Open `http://127.0.0.1:8088/` in your browser.

### Is Serving It Safe?

- **Local Development (`127.0.0.1` loopback): YES — Safe.**
  - `infra/scripts/serve-docs.py` defaults to `127.0.0.1` and **refuses non-loopback addresses** unless `--allow-non-loopback` is explicitly supplied.
  - All file reads are confined strictly inside `docs/` via canonical `Path.resolve().is_relative_to(...)` traversal checks, blocking dotfiles and symlinks outside `docs/`.
  - Markdown rendering escapes all HTML (`html.escape`) and serves static SVGs with `Content-Security-Policy: default-src 'self'; script-src 'none'; style-src 'self'; img-src 'self'; object-src 'none'; frame-ancestors 'none'`, `X-Frame-Options: DENY`, `X-Content-Type-Options: nosniff`, `Referrer-Policy: no-referrer`, and `Cache-Control: no-store`.
  - The documentation itself contains zero credentials, private keys, tokens, or PII.
- **Public Internet / Production Exposure (unauthenticated): NOT RECOMMENDED.**
  - Do **not** bind this preview server to `0.0.0.0` or expose internal architecture docs (topology, port maps, container internals, security controls) unauthenticated on the public internet. For shared team previews, terminate TLS and gate behind SSO/VPN (e.g., Tailscale, GitHub Enterprise, or an authenticated static gateway).
