# `apps/web/` — Agent Governance & Frontend/BFF Architecture

## Role & Ownership
`apps/web` is the isolated **Next.js 15 / React 19 / TypeScript** web application and Backend-for-Frontend (BFF) for BidPulse.

### Directory & Component Structure
- `src/middleware.ts` — Per-request CSP nonce generation (`default-src 'self'; script-src 'self' 'nonce-...'`, zero `unsafe-inline` / `unsafe-eval`), `X-Frame-Options: DENY`, `X-Content-Type-Options: nosniff`, `Referrer-Policy: no-referrer`.
- `src/app/api/bff/[...path]/route.ts` & `src/lib/bff.ts` — Allow-listed same-origin BFF proxy forwarding `/api/bff/{auth,auctions,wallet,notifications,admin}/*` to `CORE_API_URL`, rejecting path traversal and enforcing `Cache-Control: no-store`.
- `src/app/api/health/route.ts` — Container health endpoint (`GET /api/health`).
- `src/lib/contracts.ts` — Strict TypeScript interfaces mirroring `contracts/schemas/ws/v1/` and `contracts/openapi/v1/api.yaml`, plus `formatMoney`, `maskEmail`, `computeRemainingMs`, and `formatCountdown`.
- `src/lib/api-client.ts` — Same-origin BFF fetch client carrying in-memory `X-CSRF-Token` on state-changing calls.
- `src/lib/phoenix-socket.ts` — Zero-dependency Phoenix v2 JSON Wire Protocol client authenticating via `POST /api/bff/auth/ws-ticket`.
- `src/context/AuthContext.tsx` & `src/context/NotificationContext.tsx` — In-memory session/CSRF state, `user:<user_id>` real-time notification subscription, unread counter, and toast stack.
- `src/components/` & `src/app/` — `AuctionLobby` (`/`), `AuctionRoom` (`/auctions/[id]`), `NotificationCenter`, `ToastStack`, `WalletPage` (`/wallet`), `LoginPage` (`/login`), and role-gated `AdminPanel` (`/admin`, including Demo Mode controls).

## Security & Frontend Invariants (Mandatory)
- **Zero Browser Token Storage:** NEVER store session tokens, JWTs, CSRF tokens, or WS tickets in `localStorage` or `sessionStorage`. On logout, clear in-memory React state, disconnect WebSockets, and trigger a full redirect (`window.location.href = "/login"`).
- **XSS Prevention:** Rely exclusively on React JSX auto-escaping. NEVER use `dangerouslySetInnerHTML`, `innerHTML`, `outerHTML`, `document.write`, or inline `<style>`/`style={{...}}`.
- **Non-Blocking UI:** NEVER use native `alert()`, `confirm()`, or `prompt()`; use accessible React modals (`AdminPanel` cancel dialog).
- **PII & Debug Hygiene:** Mask emails in shared UI (`maskEmail`); NEVER `console.log`, `console.warn`, or `console.error` user objects or tokens.

## Build, Lint & Test Commands
- **Install:** `cd apps/web && npm ci`
- **Typecheck:** `cd apps/web && npm run typecheck`
- **Lint:** `cd apps/web && npm run lint`
- **Tests:** `cd apps/web && npm test`
- **Production Build:** `cd apps/web && npm run build`
- **Docker Build (repo root context):** `docker build -f apps/web/Dockerfile -t bidpulse/web:local .`

## Forbidden Boundaries
- **DO NOT** import Go or Elixir source files or connect to PostgreSQL, Redis, or gRPC directly.
- **DO NOT** deviate from `contracts/schemas/ws/v1/` or `contracts/openapi/v1/api.yaml` payloads.
- **DO NOT** trust client-side role checks alone — every admin action is enforced server-side in `core-go`.
