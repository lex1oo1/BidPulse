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
  - Markdown rendering escapes all HTML (`html.escape`) and serves static SVGs with `Content-Security-Policy: default-src 'self'; script-src 'none'; style-src 'self'; img-src 'self'; object-src 'none'; base-uri 'self'; frame-ancestors 'none'; form-action 'self'`, `X-Frame-Options: DENY`, `X-Content-Type-Options: nosniff`, `Referrer-Policy: no-referrer`, and `Cache-Control: no-store` (plus HSTS when TLS is enabled).
  - The documentation itself contains zero credentials, private keys, tokens, or PII.
- **Public Internet Exposure (unauthenticated): BLOCKED (Fail-Closed).**
  - Non-loopback bindings exit with code `2` unless `--allow-non-loopback`, separate authentication credentials (`DOCS_AUTH_USER` + `DOCS_AUTH_PASSWORD_HASH` or `DOCS_AUTH_PASSWORD`), **and** either direct TLS (`--tls-cert` / `--tls-key`) or `--behind-tls-proxy` are configured.

### Serving on the Internet with Separate Credentials

`infra/scripts/serve-docs.py` uses dedicated credentials (`DOCS_AUTH_USER`, `DOCS_AUTH_PASSWORD_HASH` / `DOCS_AUTH_PASSWORD`) completely independent from `DEMO_ADMIN_PASSWORD` and platform Postgres/Redis secrets.

1. Generate a salted `scrypt` password hash interactively (minimum 12 characters):

```bash
python3 infra/scripts/serve-docs.py --hash-password
```

2. Export separate docs credentials (never reuse `DEMO_ADMIN_PASSWORD`):

```bash
export DOCS_AUTH_USER="docs-reviewer"
export DOCS_AUTH_PASSWORD_HASH="scrypt$16384$8$1$<base64-salt>$<base64-digest>"
```

3. Start with **direct TLS** (TLS 1.2+):

```bash
python3 infra/scripts/serve-docs.py \
  --host 0.0.0.0 \
  --port 8443 \
  --allow-non-loopback \
  --tls-cert /path/to/fullchain.pem \
  --tls-key /path/to/privkey.pem
```

Or run behind a **TLS-terminating reverse proxy** (such as Caddy or Nginx terminating HTTPS on `443` and forwarding to loopback or an internal interface):

```bash
python3 infra/scripts/serve-docs.py \
  --host 127.0.0.1 \
  --port 8088 \
  --require-auth \
  --behind-tls-proxy
```

- Browser clients sign in at `POST /login` (zero-JS CSRF-protected HTML form, per-IP brute-force rate limit of 5 failures/60s, `__Host-bidpulse_docs_session` `HttpOnly; Secure; SameSite=Strict` cookie).
- Programmatic/CLI clients may also authenticate with `Authorization: Basic ...`.
- Only `GET /healthz`, `GET /static/style.css`, and `/login` are accessible without authentication when auth is active.

### Deploying on Coolify

`docker-compose.coolify.yml` packages the full BidPulse stack together with the dedicated `docs` container (`infra/docker/Dockerfile.docs`) for TLS-terminating reverse proxies (Traefik in Coolify).

1. Generate a Docker Compose / Coolify-safe `scrypt:` hash (avoids `$` variable interpolation):

```bash
python3 infra/scripts/serve-docs.py --hash-password --format colon
```

2. Set `DOCS_AUTH_USER` and `DOCS_AUTH_PASSWORD_HASH` in Coolify's Environment Variables alongside `ALLOWED_ORIGINS` and `NEXT_PUBLIC_REALTIME_WS_URL`, then pick one URL layout:
   - **Dedicated subdomain (`https://docs.yourdomain.com`):** leave `DOCS_BASE_PATH` empty and assign `https://docs.yourdomain.com:8088` to the `docs` service.
   - **Same-site path (`https://bidpulse.yourdomain.com/docs`):** set `DOCS_BASE_PATH=/docs` and assign `https://bidpulse.yourdomain.com/docs:8088` (do **not** strip the `/docs` prefix in Traefik).
