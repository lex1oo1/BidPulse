# `apps/web/` — Agent Governance & Frontend/BFF Architecture

## Role & Ownership
`apps/web` is the **Next.js / TypeScript web application and Backend-for-Frontend (BFF)** for BidPulse.

### Owned Domains
1. **BFF Layer (`/api/bff/*`):** Proxies authenticated browser requests to `core-go` over internal service URLs, sets/forwards hardened `__Host-bidpulse_session` cookies and CSRF tokens, exchanges single-use WebSocket tickets (`POST /api/v1/auth/ws-ticket`) without persisting credentials in browser storage, and sets `Cache-Control: no-store` on private responses.
2. **Bidder Experience:**
   - Auction Lobby (`lobby:auctions` live updates, filtering, status badges).
   - Live Auction Room (`auction:<id>`): server-synced countdown timer, real-time bid ladder, Presence viewer count, anti-sniping extension indicator, and idempotent bid submission.
   - Wallet & Escrow View: available vs. locked escrow balance and double-entry ledger history.
3. **Notifications Subsystem:**
   - Dedicated `user:<user_id>` Phoenix Channel subscription receiving real-time `OUTBID` (with released escrow amount), `AUCTION_WON`, `AUCTION_LOST`, and `AUCTION_ENDING_SOON` events.
   - Real-time toast stack + persistent Notification Center (bell icon with live unread counter, mark-single-read, mark-all-read, and email/webhook preferences).
4. **Admin Panel:** Role-gated (`role === 'admin'`) auction creation/cancellation, audit log viewer, live platform telemetry links, and Demo Mode controls (start/stop/inspect `bot-fleet`).

## Security & Frontend Invariants (Mandatory)
- **Zero Browser Token Storage:** NEVER store session tokens, JWTs, or WS tickets in `localStorage` or `sessionStorage`. Auth relies strictly on `HttpOnly`, `Secure`, `SameSite=Lax` (`__Host-`) cookies + CSRF header validation on state-changing calls. On logout, clear all in-memory React/store state and perform a hard navigation to `/login`.
- **XSS Prevention:** Rely exclusively on React JSX auto-escaping. NEVER use `dangerouslySetInnerHTML`, `innerHTML`, `outerHTML`, `document.write`, or `insertAdjacentHTML`. If rich-text rendering is ever introduced, sanitize with `DOMPurify` first.
- **CSP & Security Headers:** Configure strict `Content-Security-Policy` (no `unsafe-inline` or `unsafe-eval`), `X-Frame-Options: DENY`, `frame-ancestors 'none'`, `X-Content-Type-Options: nosniff`, and restrictive `Permissions-Policy`.
- **PII & Debug Hygiene:** Mask emails/sensitive fields in shared UI views; NEVER `console.log`, `console.warn`, or `console.error` full user profile objects, tokens, or stack traces.
- **Non-Blocking UI:** NEVER use native `alert()`, `confirm()`, or `prompt()`; use accessible React modal/dialog components.

## Local Commands (Active from Level 5+)
- `npm run lint`
- `npm run typecheck`
- `npm test`
- `npm run build`

## Forbidden Boundaries
- **DO NOT** import Go or Elixir source files or connect to PostgreSQL, Redis, or gRPC directly.
- **DO NOT** deviate from `contracts/schemas/ws/v1/` or `contracts/openapi/v1/api.yaml` payloads.
- **DO NOT** trust client-side role checks alone — every admin action is enforced server-side in `core-go`.
