#!/usr/bin/env python3
"""
Hardened documentation server for BidPulse `docs/` (loopback or authenticated TLS).

Security controls:
- Binds strictly to loopback addresses unless --allow-non-loopback is passed.
- Non-loopback bindings fail closed unless separate scrypt credentials AND direct TLS
  (--tls-cert/--tls-key) or explicit --behind-tls-proxy are configured.
- Supports zero-JS session cookies (SHA-256 hashed CSPRNG tokens, __Host- prefix under TLS),
  CSRF token verification on POST forms, per-IP login rate limiting, and HTTP Basic auth.
- Resolves every path cleanly inside the canonical `docs/` root (no traversal,
  no dotfiles, no symlink escape).
- Escapes all Markdown text with html.escape before rendering and strips unsafe
  link schemes (`javascript:`, `data:`, etc.).
- Sets strict response headers (`Content-Security-Policy` with `script-src 'none'` and
  `form-action 'self'`, `X-Frame-Options: DENY`, `X-Content-Type-Options: nosniff`,
  `Referrer-Policy: no-referrer`, `Cache-Control: no-store`, and HSTS under TLS).
"""

from __future__ import annotations

import argparse
import base64
import binascii
from collections import deque
from dataclasses import dataclass
import getpass
import hashlib
import hmac
import html
from http import HTTPStatus
from http.cookies import CookieError, SimpleCookie
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
import ipaddress
import os
from pathlib import Path
import posixpath
import re
import secrets
import signal
import ssl
import sys
import threading
import time
from functools import partial
from urllib.parse import parse_qs, unquote, urlparse

SAFE_CSS = """
:root {
  color-scheme: dark;
  --bg: #0b1220;
  --panel: #111a2e;
  --border: #25344f;
  --text: #e2e8f0;
  --muted: #94a3b8;
  --accent: #38bdf8;
  --code-bg: #0f172a;
}
* { box-sizing: border-box; }
body {
  margin: 0;
  font-family: ui-sans-serif, system-ui, -apple-system, BlinkMacSystemFont, "Segoe UI", sans-serif;
  background: var(--bg);
  color: var(--text);
  line-height: 1.65;
  display: flex;
  min-height: 100vh;
}
nav.sidebar {
  width: 280px;
  flex-shrink: 0;
  background: var(--panel);
  border-right: 1px solid var(--border);
  padding: 1.5rem 1.25rem;
  position: sticky;
  top: 0;
  max-height: 100vh;
  overflow-y: auto;
}
nav.sidebar h2 {
  font-size: 0.95rem;
  text-transform: uppercase;
  letter-spacing: 0.06em;
  color: var(--accent);
  margin: 0 0 1rem 0;
}
nav.sidebar .group {
  margin-top: 1.25rem;
  font-size: 0.78rem;
  font-weight: 700;
  text-transform: uppercase;
  letter-spacing: 0.05em;
  color: var(--muted);
}
nav.sidebar a {
  display: block;
  color: var(--text);
  text-decoration: none;
  padding: 0.4rem 0.6rem;
  margin: 0.15rem 0;
  border-radius: 6px;
  font-size: 0.92rem;
}
nav.sidebar a:hover, nav.sidebar a.active {
  background: rgba(56, 189, 248, 0.14);
  color: var(--accent);
}
main {
  flex: 1;
  max-width: 1100px;
  padding: 2rem 2.5rem 4rem;
  overflow-x: auto;
}
h1, h2, h3, h4 {
  color: #f8fafc;
  margin-top: 1.75rem;
  margin-bottom: 0.75rem;
  line-height: 1.3;
}
h1 {
  margin-top: 0;
  font-size: 1.95rem;
  border-bottom: 1px solid var(--border);
  padding-bottom: 0.6rem;
}
h2 {
  font-size: 1.4rem;
  border-bottom: 1px solid rgba(37, 52, 79, 0.6);
  padding-bottom: 0.35rem;
}
a { color: var(--accent); }
hr {
  border: 0;
  border-top: 1px solid var(--border);
  margin: 1.75rem 0;
}
code {
  font-family: ui-monospace, SFMono-Regular, Menlo, Monaco, Consolas, monospace;
  font-size: 0.88em;
  background: var(--code-bg);
  padding: 0.15rem 0.38rem;
  border-radius: 4px;
  border: 1px solid var(--border);
}
pre {
  background: var(--code-bg);
  border: 1px solid var(--border);
  border-radius: 8px;
  padding: 1rem;
  overflow-x: auto;
}
pre code {
  border: 0;
  padding: 0;
  background: transparent;
  font-size: 0.85rem;
}
details.mermaid-source {
  margin: 0.75rem 0 1.5rem;
  border: 1px solid var(--border);
  border-radius: 8px;
  background: var(--code-bg);
  padding: 0.45rem 0.75rem;
}
details.mermaid-source summary {
  cursor: pointer;
  font-size: 0.78rem;
  color: var(--accent);
  font-weight: 700;
  text-transform: uppercase;
  letter-spacing: 0.05em;
}
details.mermaid-source pre {
  margin: 0.65rem 0 0.25rem;
  border: 0;
  padding: 0.5rem 0;
}
table {
  width: 100%;
  border-collapse: collapse;
  margin: 1rem 0 1.5rem;
  font-size: 0.92rem;
}
th, td {
  border: 1px solid var(--border);
  padding: 0.55rem 0.75rem;
  text-align: left;
  vertical-align: top;
}
th {
  background: var(--panel);
  color: #f8fafc;
  font-weight: 600;
}
tr:nth-child(even) td { background: rgba(17, 26, 46, 0.45); }
figure {
  margin: 1.25rem 0;
  padding: 0.75rem;
  background: var(--panel);
  border: 1px solid var(--border);
  border-radius: 10px;
}
figure img {
  display: block;
  width: 100%;
  height: auto;
  border-radius: 6px;
}
figure figcaption {
  margin-top: 0.5rem;
  font-size: 0.85rem;
  color: var(--muted);
  text-align: center;
}
blockquote {
  margin: 1rem 0;
  padding: 0.7rem 1rem;
  border-left: 3px solid var(--accent);
  background: rgba(56, 189, 248, 0.08);
  border-radius: 0 6px 6px 0;
}
.badge {
  display: inline-block;
  margin-top: 1.5rem;
  padding: 0.45rem 0.65rem;
  border-radius: 6px;
  background: rgba(16, 185, 129, 0.12);
  border: 1px solid rgba(16, 185, 129, 0.35);
  color: #6ee7b7;
  font-size: 0.8rem;
}
.logout-form {
  margin-top: 1rem;
}
.logout-btn,
.login-btn {
  display: inline-block;
  padding: 0.5rem 0.9rem;
  border-radius: 6px;
  border: 1px solid var(--border);
  background: rgba(56, 189, 248, 0.16);
  color: var(--text);
  font-size: 0.88rem;
  font-weight: 600;
  cursor: pointer;
}
.logout-btn:hover,
.login-btn:hover {
  background: rgba(56, 189, 248, 0.28);
  color: #f8fafc;
}
.login-card {
  max-width: 420px;
  margin: 3rem auto;
  padding: 1.75rem;
  background: var(--panel);
  border: 1px solid var(--border);
  border-radius: 10px;
}
.login-card label {
  display: block;
  margin-top: 0.9rem;
  margin-bottom: 0.35rem;
  font-size: 0.88rem;
  color: var(--muted);
}
.login-card input[type="text"],
.login-card input[type="password"] {
  width: 100%;
  padding: 0.55rem 0.7rem;
  border-radius: 6px;
  border: 1px solid var(--border);
  background: var(--code-bg);
  color: var(--text);
  font-size: 0.95rem;
}
.login-card .login-btn {
  margin-top: 1.25rem;
  width: 100%;
}
.login-error {
  margin-top: 0.75rem;
  padding: 0.6rem 0.8rem;
  border-radius: 6px;
  border: 1px solid rgba(248, 113, 113, 0.45);
  background: rgba(248, 113, 113, 0.12);
  color: #fca5a5;
  font-size: 0.88rem;
}
@media (max-width: 900px) {
  body { flex-direction: column; }
  nav.sidebar { width: 100%; position: static; max-height: none; }
  main { padding: 1.25rem; }
}
""".strip()

NAV_ITEMS = [
    ("C4 & UML Home", "/"),
    ("L1: System Context", "/c4/01-system-context.md"),
    ("L2: Containers", "/c4/02-containers.md"),
    ("L3: Components", "/c4/03-components.md"),
    ("L4: Code & UML", "/c4/04-code-and-uml.md"),
]

COMPANION_ITEMS = [
    ("System Architecture", "/architecture.md"),
    ("Data Model & Escrow", "/data-model.md"),
    ("ADR-001 Polyglot", "/adr/001-polyglot-architecture.md"),
]

LINK_RE = re.compile(r"(!?)\[([^\]]+)\]\(([^)\s]+)\)")
BOLD_RE = re.compile(r"\*\*([^*]+)\*\*")
CODE_SPAN_RE = re.compile(r"`([^`]+)`")


USERNAME_RE = re.compile(r"^\S{1,64}$")
BASE_PATH_RE = re.compile(r"^(/[a-zA-Z0-9_-]+)+$")
MIN_PASSWORD_LEN = 12
MAX_PASSWORD_BYTES = 1024
SCRYPT_MAXMEM = 32 * 1024 * 1024
SCRYPT_DEFAULT_N = 16384
SCRYPT_DEFAULT_R = 8
SCRYPT_DEFAULT_P = 1
SCRYPT_DKLEN = 32
MAX_FORM_BODY_BYTES = 4096

SESSION_IDLE_TTL_SECONDS = 30 * 60
SESSION_MAX_TTL_SECONDS = 8 * 60 * 60
MAX_SESSIONS = 1000
CSRF_TTL_SECONDS = 60 * 60
MAX_CSRF_TOKENS = 2000
LOGIN_RATE_LIMIT_WINDOW_SECONDS = 60
LOGIN_RATE_LIMIT_MAX_FAILURES = 5
MAX_RATE_LIMIT_IPS = 10_000
SOCKET_IO_TIMEOUT_SECONDS = 10.0


def is_loopback_host(host: str) -> bool:
    if host.lower() == "localhost":
        return True
    try:
        return ipaddress.ip_address(host).is_loopback
    except ValueError:
        return False


def validate_username(username: str) -> str:
    if not USERNAME_RE.fullmatch(username):
        raise ValueError("DOCS_AUTH_USER must be 1..64 non-whitespace characters.")
    return username


def normalize_base_path(raw: str) -> str:
    if raw in ("", "/"):
        return ""
    if not raw.startswith("/") or any(ch.isspace() for ch in raw):
        raise ValueError(
            f"Invalid DOCS_BASE_PATH {raw!r}: must start with '/' and contain no whitespace."
        )
    trimmed = raw.rstrip("/")
    if not BASE_PATH_RE.fullmatch(trimmed):
        raise ValueError(
            f"Invalid DOCS_BASE_PATH {raw!r}: only URL-safe path segments [a-zA-Z0-9_-] are allowed."
        )
    return trimmed


def with_base_path(base_path: str, path: str) -> str:
    if not base_path:
        return path
    if path == "/":
        return f"{base_path}/"
    return f"{base_path}{path}"


def parse_scrypt_hash(encoded: str) -> tuple[int, int, int, bytes, bytes]:
    sep = ":" if encoded.startswith("scrypt:") else "$"
    parts = encoded.split(sep)
    if len(parts) != 6 or parts[0] != "scrypt":
        raise ValueError(
            "Invalid scrypt hash format; expected scrypt$n$r$p$salt$digest or scrypt:n:r:p:salt:digest."
        )
    try:
        n = int(parts[1])
        r = int(parts[2])
        p = int(parts[3])
        salt = base64.b64decode(parts[4].encode("ascii"), validate=True)
        digest = base64.b64decode(parts[5].encode("ascii"), validate=True)
    except (ValueError, UnicodeEncodeError, binascii.Error) as exc:
        raise ValueError("Malformed scrypt parameters or base64 payload.") from exc

    if n < 1024 or n > 65536 or (n & (n - 1)) != 0:
        raise ValueError("scrypt N must be a power of 2 between 1024 and 65536.")
    if r < 1 or r > 16 or p < 1 or p > 4:
        raise ValueError("scrypt r must be 1..16 and p must be 1..4.")
    if 128 * n * r > SCRYPT_MAXMEM:
        raise ValueError("scrypt memory cost exceeds 32 MiB safety cap.")
    if len(salt) < 16 or len(salt) > 64:
        raise ValueError("scrypt salt length must be 16..64 bytes.")
    if len(digest) < 32 or len(digest) > 64:
        raise ValueError("scrypt digest length must be 32..64 bytes.")
    return n, r, p, salt, digest


def hash_password(
    password: str,
    *,
    n: int = SCRYPT_DEFAULT_N,
    r: int = SCRYPT_DEFAULT_R,
    p: int = SCRYPT_DEFAULT_P,
    sep: str = "$",
) -> str:
    if sep not in {"$", ":"}:
        raise ValueError("scrypt delimiter must be '$' or ':'.")
    if len(password) < MIN_PASSWORD_LEN:
        raise ValueError(f"Password must be at least {MIN_PASSWORD_LEN} characters.")
    pw_bytes = password.encode("utf-8")
    if len(pw_bytes) > MAX_PASSWORD_BYTES:
        raise ValueError(f"Password exceeds maximum length ({MAX_PASSWORD_BYTES} bytes).")
    salt = secrets.token_bytes(16)
    digest = hashlib.scrypt(
        pw_bytes,
        salt=salt,
        n=n,
        r=r,
        p=p,
        maxmem=SCRYPT_MAXMEM,
        dklen=SCRYPT_DKLEN,
    )
    salt_b64 = base64.b64encode(salt).decode("ascii")
    digest_b64 = base64.b64encode(digest).decode("ascii")
    return sep.join(("scrypt", str(n), str(r), str(p), salt_b64, digest_b64))


def verify_password(password: str, encoded_hash: str) -> bool:
    pw_bytes = password.encode("utf-8")
    if len(pw_bytes) > MAX_PASSWORD_BYTES:
        return False
    n, r, p, salt, expected_digest = parse_scrypt_hash(encoded_hash)
    derived = hashlib.scrypt(
        pw_bytes,
        salt=salt,
        n=n,
        r=r,
        p=p,
        maxmem=SCRYPT_MAXMEM,
        dklen=len(expected_digest),
    )
    return hmac.compare_digest(derived, expected_digest)


@dataclass
class SessionRecord:
    created_at: float
    last_seen: float
    expires_at: float


@dataclass
class CsrfRecord:
    expires_at: float
    binding: str


class AuthManager:
    """Thread-safe session, CSRF, Basic Auth, and per-IP login rate-limit manager."""

    def __init__(self, username: str, password_hash: str, *, secure_cookies: bool) -> None:
        self.username = validate_username(username)
        parse_scrypt_hash(password_hash)
        self.password_hash = password_hash
        self.secure_cookies = secure_cookies
        self.cookie_name = "__Host-bidpulse_docs_session" if secure_cookies else "bidpulse_docs_session"
        self._lock = threading.Lock()
        self._sessions: dict[str, SessionRecord] = {}
        self._csrf_tokens: dict[str, CsrfRecord] = {}
        self._failed_logins: dict[str, deque[float]] = {}

    @staticmethod
    def _digest_token(raw_token: str) -> str:
        return hashlib.sha256(raw_token.encode("utf-8")).hexdigest()

    def _prune_sessions_locked(self, now: float) -> None:
        expired = [
            key
            for key, rec in self._sessions.items()
            if now > rec.expires_at or (now - rec.last_seen) > SESSION_IDLE_TTL_SECONDS
        ]
        for key in expired:
            del self._sessions[key]

    def _prune_csrf_locked(self, now: float) -> None:
        expired = [key for key, rec in self._csrf_tokens.items() if now > rec.expires_at]
        for key in expired:
            del self._csrf_tokens[key]

    def _prune_ip_failures_locked(self, ip: str, now: float) -> deque[float] | None:
        attempts = self._failed_logins.get(ip)
        if attempts is None:
            return None
        cutoff = now - LOGIN_RATE_LIMIT_WINDOW_SECONDS
        while attempts and attempts[0] <= cutoff:
            attempts.popleft()
        if not attempts:
            del self._failed_logins[ip]
            return None
        return attempts

    def verify_credentials(self, username: str, password: str) -> bool:
        # Run password scrypt unconditionally to avoid timing differences on username mismatch.
        user_ok = hmac.compare_digest(username.encode("utf-8"), self.username.encode("utf-8"))
        pw_ok = verify_password(password, self.password_hash)
        return bool(user_ok & pw_ok)

    def is_rate_limited(self, client_ip: str) -> bool:
        now = time.monotonic()
        with self._lock:
            attempts = self._prune_ip_failures_locked(client_ip, now)
            return attempts is not None and len(attempts) >= LOGIN_RATE_LIMIT_MAX_FAILURES

    def record_login_failure(self, client_ip: str) -> None:
        now = time.monotonic()
        with self._lock:
            attempts = self._prune_ip_failures_locked(client_ip, now)
            if attempts is None:
                if len(self._failed_logins) >= MAX_RATE_LIMIT_IPS:
                    for stale_ip in list(self._failed_logins):
                        self._prune_ip_failures_locked(stale_ip, now)
                    while len(self._failed_logins) >= MAX_RATE_LIMIT_IPS:
                        oldest_ip = next(iter(self._failed_logins))
                        del self._failed_logins[oldest_ip]
                attempts = deque()
                self._failed_logins[client_ip] = attempts
            attempts.append(now)

    def clear_login_failures(self, client_ip: str) -> None:
        with self._lock:
            self._failed_logins.pop(client_ip, None)

    def create_session(self) -> tuple[str, str]:
        now = time.monotonic()
        raw_token = secrets.token_urlsafe(32)
        digest = self._digest_token(raw_token)
        with self._lock:
            self._prune_sessions_locked(now)
            while len(self._sessions) >= MAX_SESSIONS:
                oldest_key = min(self._sessions, key=lambda k: self._sessions[k].last_seen)
                del self._sessions[oldest_key]
            self._sessions[digest] = SessionRecord(
                created_at=now,
                last_seen=now,
                expires_at=now + SESSION_MAX_TTL_SECONDS,
            )
        return raw_token, digest

    def validate_session(self, raw_token: str) -> str | None:
        if not raw_token or len(raw_token) > 256:
            return None
        now = time.monotonic()
        digest = self._digest_token(raw_token)
        with self._lock:
            rec = self._sessions.get(digest)
            if rec is None:
                return None
            if now > rec.expires_at or (now - rec.last_seen) > SESSION_IDLE_TTL_SECONDS:
                del self._sessions[digest]
                return None
            rec.last_seen = now
            return digest

    def revoke_session(self, raw_token: str) -> None:
        if not raw_token:
            return
        digest = self._digest_token(raw_token)
        with self._lock:
            self._sessions.pop(digest, None)

    def issue_csrf_token(self, *, binding: str) -> str:
        now = time.monotonic()
        raw_token = secrets.token_urlsafe(24)
        digest = self._digest_token(raw_token)
        with self._lock:
            self._prune_csrf_locked(now)
            while len(self._csrf_tokens) >= MAX_CSRF_TOKENS:
                oldest_key = min(self._csrf_tokens, key=lambda k: self._csrf_tokens[k].expires_at)
                del self._csrf_tokens[oldest_key]
            self._csrf_tokens[digest] = CsrfRecord(
                expires_at=now + CSRF_TTL_SECONDS,
                binding=binding,
            )
        return raw_token

    def validate_csrf_token(self, raw_token: str, *, expected_binding: str) -> bool:
        if not raw_token or len(raw_token) > 256:
            return False
        now = time.monotonic()
        digest = self._digest_token(raw_token)
        with self._lock:
            rec = self._csrf_tokens.get(digest)
            if rec is None or now > rec.expires_at:
                self._csrf_tokens.pop(digest, None)
                return False
            if not hmac.compare_digest(rec.binding, expected_binding):
                return False
            del self._csrf_tokens[digest]
            return True

    def format_session_cookie(self, raw_token: str) -> str:
        secure_attr = "; Secure" if self.secure_cookies else ""
        return (
            f"{self.cookie_name}={raw_token}; Path=/; HttpOnly{secure_attr}; "
            f"SameSite=Strict; Max-Age={SESSION_MAX_TTL_SECONDS}"
        )

    def format_clear_cookie(self) -> str:
        secure_attr = "; Secure" if self.secure_cookies else ""
        return f"{self.cookie_name}=; Path=/; HttpOnly{secure_attr}; SameSite=Strict; Max-Age=0"


def sanitize_href(raw_url: str, current_web_dir: str, *, base_path: str = "") -> str | None:
    parsed = urlparse(raw_url.strip())
    if parsed.scheme in {"http", "https"}:
        return raw_url.strip()
    if parsed.scheme:
        return None
    target_path = parsed.path
    if not target_path:
        return f"#{parsed.fragment}" if parsed.fragment else "#"
    if target_path.startswith("/"):
        joined = posixpath.normpath(target_path)
    else:
        joined = posixpath.normpath(posixpath.join(current_web_dir, target_path))
    if joined.startswith("../") or joined == "..":
        return None
    if not (joined.endswith(".md") or joined.endswith(".svg")):
        return None
    if not joined.startswith("/"):
        joined = "/" + joined
    prefixed = with_base_path(base_path, joined)
    return f"{prefixed}#{parsed.fragment}" if parsed.fragment else prefixed


def format_inline(text: str, current_web_dir: str, *, base_path: str = "") -> str:
    tokens: list[str] = []

    def stash(html_fragment: str) -> str:
        idx = len(tokens)
        tokens.append(html_fragment)
        return f"\x00TOK{idx}\x00"

    def replace_code(match: re.Match[str]) -> str:
        return stash(f"<code>{html.escape(match.group(1))}</code>")

    def replace_link(match: re.Match[str]) -> str:
        is_img, label, raw_target = match.group(1), match.group(2), match.group(3)
        safe_url = sanitize_href(raw_target, current_web_dir, base_path=base_path)
        escaped_label = html.escape(label)
        if not safe_url:
            return escaped_label
        if is_img == "!" and safe_url.endswith(".svg"):
            return stash(
                f'<figure><img src="{html.escape(safe_url)}" alt="{escaped_label}" />'
                f"<figcaption>{escaped_label}</figcaption></figure>"
            )
        rel = ' rel="noopener noreferrer"' if safe_url.startswith(("http://", "https://")) else ""
        return stash(f'<a href="{html.escape(safe_url)}"{rel}>{escaped_label}</a>')

    working = CODE_SPAN_RE.sub(replace_code, text)
    working = LINK_RE.sub(replace_link, working)
    escaped = html.escape(working)
    escaped = BOLD_RE.sub(lambda m: f"<strong>{m.group(1)}</strong>", escaped)

    for idx, frag in enumerate(tokens):
        escaped = escaped.replace(f"\x00TOK{idx}\x00", frag)
    return escaped


def render_markdown(md_text: str, current_web_dir: str, *, base_path: str = "") -> str:
    lines = md_text.splitlines()
    out: list[str] = []
    i = 0
    in_list: str | None = None

    def inline(chunk: str) -> str:
        return format_inline(chunk, current_web_dir, base_path=base_path)

    def close_list() -> None:
        nonlocal in_list
        if in_list:
            out.append(f"</{in_list}>")
            in_list = None

    while i < len(lines):
        line = lines[i]
        stripped = line.strip()

        if stripped.startswith("```"):
            close_list()
            lang = stripped[3:].strip().lower()
            code_lines: list[str] = []
            i += 1
            while i < len(lines) and not lines[i].strip().startswith("```"):
                code_lines.append(lines[i])
                i += 1
            if lang == "mermaid":
                out.append(
                    '<details class="mermaid-source">'
                    "<summary>Mermaid Source Specification (click to expand)</summary>"
                    f"<pre><code>{html.escape(chr(10).join(code_lines))}</code></pre>"
                    "</details>"
                )
            else:
                out.append(f"<pre><code>{html.escape(chr(10).join(code_lines))}</code></pre>")
            i += 1
            continue

        if not stripped:
            close_list()
            i += 1
            continue

        if stripped in {"---", "***"}:
            close_list()
            out.append("<hr />")
            i += 1
            continue

        heading_match = re.match(r"^(#{1,4})\s+(.+)$", stripped)
        if heading_match:
            close_list()
            level = len(heading_match.group(1))
            out.append(f"<h{level}>{inline(heading_match.group(2))}</h{level}>")
            i += 1
            continue

        if stripped.startswith("|") and i + 1 < len(lines) and re.match(r"^\|[\s:|-]+\|?$", lines[i + 1].strip()):
            close_list()
            headers = [c.strip() for c in stripped.strip("|").split("|")]
            out.append("<table><thead><tr>")
            for h_cell in headers:
                out.append(f"<th>{inline(h_cell)}</th>")
            out.append("</tr></thead><tbody>")
            i += 2
            while i < len(lines) and lines[i].strip().startswith("|"):
                row_cells = [c.strip() for c in lines[i].strip().strip("|").split("|")]
                out.append("<tr>")
                for cell in row_cells:
                    out.append(f"<td>{inline(cell)}</td>")
                out.append("</tr>")
                i += 1
            out.append("</tbody></table>")
            continue

        if stripped.startswith(">"):
            close_list()
            quote_lines = []
            while i < len(lines) and lines[i].strip().startswith(">"):
                quote_lines.append(lines[i].strip()[1:].strip())
                i += 1
            out.append(f"<blockquote>{inline(' '.join(quote_lines))}</blockquote>")
            continue

        ul_match = re.match(r"^[-*]\s+(.+)$", stripped)
        ol_match = re.match(r"^\d+\.\s+(.+)$", stripped)
        if ul_match or ol_match:
            tag = "ul" if ul_match else "ol"
            content = ul_match.group(1) if ul_match else ol_match.group(1)
            if in_list != tag:
                close_list()
                out.append(f"<{tag}>")
                in_list = tag
            out.append(f"<li>{inline(content)}</li>")
            i += 1
            continue

        close_list()
        para_lines = [stripped]
        i += 1
        while i < len(lines):
            nxt = lines[i].strip()
            if (
                not nxt
                or nxt.startswith(("#", "```", ">", "|", "---", "***"))
                or re.match(r"^[-*]\s+", nxt)
                or re.match(r"^\d+\.\s+", nxt)
            ):
                break
            para_lines.append(nxt)
            i += 1
        out.append(f"<p>{inline(' '.join(para_lines))}</p>")

    close_list()
    return "\n".join(out)


def build_page(
    title: str,
    body_html: str,
    active_path: str,
    *,
    base_path: str = "",
    badge_text: str = "Loopback Only • CSP script-src 'none'",
    logout_csrf_token: str | None = None,
) -> bytes:
    nav_links = []
    for label, href in NAV_ITEMS:
        cls = ' class="active"' if active_path == href else ""
        full_href = html.escape(with_base_path(base_path, href), quote=True)
        nav_links.append(f'<a href="{full_href}"{cls}>{html.escape(label)}</a>')

    comp_links = []
    for label, href in COMPANION_ITEMS:
        cls = ' class="active"' if active_path == href else ""
        full_href = html.escape(with_base_path(base_path, href), quote=True)
        comp_links.append(f'<a href="{full_href}"{cls}>{html.escape(label)}</a>')

    logout_block = ""
    if logout_csrf_token:
        escaped_csrf = html.escape(logout_csrf_token, quote=True)
        logout_action = html.escape(with_base_path(base_path, "/logout"), quote=True)
        logout_block = (
            f'<form class="logout-form" method="post" action="{logout_action}">'
            f'<input type="hidden" name="csrf_token" value="{escaped_csrf}" />'
            '<button class="logout-btn" type="submit">Sign Out</button>'
            "</form>"
        )

    stylesheet_href = html.escape(with_base_path(base_path, "/static/style.css"), quote=True)
    doc = f"""<!DOCTYPE html>
<html lang="en">
<head>
  <meta charset="utf-8" />
  <meta name="viewport" content="width=device-width, initial-scale=1" />
  <title>{html.escape(title)} — BidPulse C4 Docs</title>
  <link rel="stylesheet" href="{stylesheet_href}" />
</head>
<body>
  <nav class="sidebar" aria-label="Architecture navigation">
    <h2>BidPulse C4 + UML</h2>
    <div class="group">C4 Abstraction Layers</div>
    {"".join(nav_links)}
    <div class="group">Reference Docs</div>
    {"".join(comp_links)}
    <div class="badge">{html.escape(badge_text)}</div>
    {logout_block}
  </nav>
  <main>
    {body_html}
  </main>
</body>
</html>
"""
    return doc.encode("utf-8")


def build_login_page(
    csrf_token: str,
    *,
    base_path: str = "",
    error_message: str | None = None,
    badge_text: str = "Auth Required • CSP script-src 'none'",
) -> bytes:
    escaped_csrf = html.escape(csrf_token, quote=True)
    login_action = html.escape(with_base_path(base_path, "/login"), quote=True)
    error_html = (
        f'<div class="login-error" role="alert">{html.escape(error_message)}</div>'
        if error_message
        else ""
    )
    body = f"""
<section class="login-card" aria-labelledby="login-heading">
  <h1 id="login-heading">Sign in to BidPulse Docs</h1>
  <p>Separate documentation credentials are required to view architecture diagrams.</p>
  {error_html}
  <form method="post" action="{login_action}">
    <input type="hidden" name="csrf_token" value="{escaped_csrf}" />
    <label for="username">Username</label>
    <input id="username" name="username" type="text" required autocomplete="username" maxlength="64" />
    <label for="password">Password</label>
    <input id="password" name="password" type="password" required autocomplete="current-password" />
    <button class="login-btn" type="submit">Sign In</button>
  </form>
</section>
"""
    return build_page("Sign In", body, "/login", base_path=base_path, badge_text=badge_text)


class DocsHandler(BaseHTTPRequestHandler):
    def __init__(
        self,
        *args: object,
        docs_root: Path,
        auth_manager: AuthManager | None = None,
        tls_active: bool = False,
        base_path: str = "",
        **kwargs: object,
    ) -> None:
        self.docs_root = docs_root.resolve()
        self.auth_manager = auth_manager
        self.tls_active = tls_active
        self.base_path = base_path
        super().__init__(*args, **kwargs)

    def _app_path(self, route: str) -> str:
        return with_base_path(self.base_path, route)

    def _strip_base_path(self, req_path: str) -> str | None:
        if req_path == "/healthz":
            return "/healthz"
        if not self.base_path:
            return req_path
        if req_path == self.base_path:
            return "/"
        prefix = f"{self.base_path}/"
        if req_path.startswith(prefix):
            return req_path[len(self.base_path):]
        return None

    def setup(self) -> None:
        super().setup()
        self.connection.settimeout(SOCKET_IO_TIMEOUT_SECONDS)

    def log_message(self, format: str, *args: object) -> None:
        # Never log Authorization, Cookie headers, or POST form bodies.
        sys.stderr.write(f"[docs-server] {self.address_string()} - {format % args}\n")

    def badge_text(self) -> str:
        if self.auth_manager is None:
            return "Loopback Only • CSP script-src 'none'"
        if self.tls_active:
            return "Auth Required • TLS • CSP script-src 'none'"
        return "Auth Required • Loopback • CSP script-src 'none'"

    def send_security_headers(self) -> None:
        self.send_header(
            "Content-Security-Policy",
            "default-src 'self'; script-src 'none'; style-src 'self'; img-src 'self'; "
            "object-src 'none'; base-uri 'self'; frame-ancestors 'none'; form-action 'self'",
        )
        self.send_header("X-Content-Type-Options", "nosniff")
        self.send_header("X-Frame-Options", "DENY")
        self.send_header("Referrer-Policy", "no-referrer")
        self.send_header("Cache-Control", "no-store")
        if self.tls_active:
            self.send_header(
                "Strict-Transport-Security",
                "max-age=63072000; includeSubDomains",
            )

    def send_bytes(
        self,
        status: HTTPStatus,
        content_type: str,
        payload: bytes,
        *,
        extra_headers: list[tuple[str, str]] | None = None,
    ) -> None:
        self.send_response(status)
        self.send_header("Content-Type", content_type)
        self.send_header("Content-Length", str(len(payload)))
        self.send_security_headers()
        if extra_headers:
            for name, value in extra_headers:
                self.send_header(name, value)
        self.end_headers()
        if self.command != "HEAD" and payload:
            self.wfile.write(payload)

    def send_redirect(
        self,
        location: str,
        *,
        extra_headers: list[tuple[str, str]] | None = None,
    ) -> None:
        headers = [("Location", location)]
        if extra_headers:
            headers.extend(extra_headers)
        self.send_bytes(
            HTTPStatus.SEE_OTHER,
            "text/plain; charset=utf-8",
            b"",
            extra_headers=headers,
        )

    def _extract_session_cookie(self) -> str:
        if self.auth_manager is None:
            return ""
        raw_cookie = self.headers.get("Cookie", "")
        if not raw_cookie:
            return ""
        cookie = SimpleCookie()
        try:
            cookie.load(raw_cookie)
        except CookieError:
            return ""
        morsel = cookie.get(self.auth_manager.cookie_name)
        return morsel.value if morsel is not None else ""

    def _authenticate_request(self) -> tuple[bool, str | None]:
        """Authenticate session cookie or HTTP Basic header; returns (ok, session_digest)."""
        if self.auth_manager is None:
            return True, None

        raw_cookie = self._extract_session_cookie()
        if raw_cookie:
            session_digest = self.auth_manager.validate_session(raw_cookie)
            if session_digest is not None:
                return True, session_digest

        auth_header = self.headers.get("Authorization", "")
        if auth_header:
            scheme, _, encoded = auth_header.partition(" ")
            if scheme.lower() == "basic":
                client_ip = self.client_address[0]
                if self.auth_manager.is_rate_limited(client_ip):
                    self.send_bytes(
                        HTTPStatus.TOO_MANY_REQUESTS,
                        "text/plain; charset=utf-8",
                        b"Too many failed authentication attempts.",
                        extra_headers=[("Retry-After", str(LOGIN_RATE_LIMIT_WINDOW_SECONDS))],
                    )
                    return False, None

                username = ""
                password = ""
                valid_format = False
                try:
                    decoded = base64.b64decode(encoded.strip().encode("ascii"), validate=True).decode(
                        "utf-8", errors="strict"
                    )
                    user_part, sep, pass_part = decoded.partition(":")
                    if sep == ":":
                        username = user_part
                        password = pass_part
                        valid_format = True
                except (ValueError, UnicodeDecodeError, UnicodeEncodeError, binascii.Error):
                    valid_format = False

                if valid_format and self.auth_manager.verify_credentials(username, password):
                    self.auth_manager.clear_login_failures(client_ip)
                    return True, None

                self.auth_manager.record_login_failure(client_ip)
                self.send_bytes(
                    HTTPStatus.UNAUTHORIZED,
                    "text/plain; charset=utf-8",
                    b"Authentication required.",
                    extra_headers=[("WWW-Authenticate", 'Basic realm="BidPulse Docs"')],
                )
                return False, None

        clear_headers = (
            [("Set-Cookie", self.auth_manager.format_clear_cookie())] if raw_cookie else None
        )
        accept = self.headers.get("Accept", "")
        if "text/html" in accept.lower():
            self.send_redirect(self._app_path("/login"), extra_headers=clear_headers)
        else:
            headers = [('WWW-Authenticate', 'Basic realm="BidPulse Docs"')]
            if clear_headers:
                headers.extend(clear_headers)
            self.send_bytes(
                HTTPStatus.UNAUTHORIZED,
                "text/plain; charset=utf-8",
                b"Authentication required.",
                extra_headers=headers,
            )
        return False, None

    def _read_form_body(self) -> dict[str, list[str]] | None:
        content_type = self.headers.get("Content-Type", "").split(";", 1)[0].strip().lower()
        if content_type != "application/x-www-form-urlencoded":
            self.send_bytes(
                HTTPStatus.UNSUPPORTED_MEDIA_TYPE,
                "text/plain; charset=utf-8",
                b"Expected application/x-www-form-urlencoded.",
            )
            return None

        raw_len = self.headers.get("Content-Length")
        if raw_len is None:
            self.send_bytes(
                HTTPStatus.LENGTH_REQUIRED,
                "text/plain; charset=utf-8",
                b"Content-Length required.",
            )
            return None

        try:
            content_len = int(raw_len)
        except ValueError:
            self.send_bytes(HTTPStatus.BAD_REQUEST, "text/plain; charset=utf-8", b"Invalid Content-Length.")
            return None

        if content_len < 0:
            self.send_bytes(HTTPStatus.BAD_REQUEST, "text/plain; charset=utf-8", b"Invalid Content-Length.")
            return None

        if content_len > MAX_FORM_BODY_BYTES:
            self.send_bytes(
                HTTPStatus.REQUEST_ENTITY_TOO_LARGE,
                "text/plain; charset=utf-8",
                b"Request body too large.",
            )
            return None

        raw_body = self.rfile.read(content_len)
        if len(raw_body) != content_len:
            self.send_bytes(HTTPStatus.BAD_REQUEST, "text/plain; charset=utf-8", b"Incomplete request body.")
            return None

        try:
            text_body = raw_body.decode("utf-8", errors="strict")
            return parse_qs(text_body, keep_blank_values=True, max_num_fields=16)
        except (UnicodeDecodeError, ValueError):
            self.send_bytes(HTTPStatus.BAD_REQUEST, "text/plain; charset=utf-8", b"Malformed form encoding.")
            return None

    def resolve_safe_doc_file(self, req_path: str) -> Path | None:
        clean = posixpath.normpath("/" + unquote(req_path)).lstrip("/")
        if clean == "" or clean == ".":
            clean = "c4/README.md"
        elif clean == "c4":
            clean = "c4/README.md"

        # Normalize top-level C4 shortcuts cleanly
        if clean.startswith("assets/") or re.match(r"^(README|0[1-4]-[a-z-]+)\.md$", clean):
            clean = f"c4/{clean}"

        parts = [p for p in clean.split("/") if p]
        if any(p.startswith(".") or p == ".." for p in parts):
            return None

        candidate = (self.docs_root / clean).resolve()
        if not candidate.is_relative_to(self.docs_root):
            return None
        if not candidate.is_file():
            return None
        return candidate

    def do_HEAD(self) -> None:
        self.do_GET()

    def do_GET(self) -> None:
        parsed = urlparse(self.path)
        req_path = self._strip_base_path(parsed.path)
        if req_path is None:
            self.send_bytes(HTTPStatus.NOT_FOUND, "text/plain; charset=utf-8", b"Not Found")
            return

        if req_path == "/static/style.css":
            self.send_bytes(HTTPStatus.OK, "text/css; charset=utf-8", SAFE_CSS.encode("utf-8"))
            return

        if req_path == "/healthz":
            self.send_bytes(HTTPStatus.OK, "application/json; charset=utf-8", b'{"status":"ok"}')
            return

        if req_path == "/login":
            if self.auth_manager is None:
                self.send_redirect(self._app_path("/"))
                return
            raw_cookie = self._extract_session_cookie()
            if raw_cookie and self.auth_manager.validate_session(raw_cookie) is not None:
                self.send_redirect(self._app_path("/"))
                return
            csrf_token = self.auth_manager.issue_csrf_token(binding="login")
            body = build_login_page(
                csrf_token,
                base_path=self.base_path,
                badge_text=self.badge_text(),
            )
            self.send_bytes(HTTPStatus.OK, "text/html; charset=utf-8", body)
            return

        ok, session_digest = self._authenticate_request()
        if not ok:
            return

        logout_csrf: str | None = None
        if self.auth_manager is not None and session_digest is not None:
            logout_csrf = self.auth_manager.issue_csrf_token(binding=f"logout:{session_digest}")

        target = self.resolve_safe_doc_file(req_path)
        if target is None:
            body = build_page(
                "Not Found",
                "<h1>404 Not Found</h1><p>Document not found.</p>",
                "/",
                base_path=self.base_path,
                badge_text=self.badge_text(),
                logout_csrf_token=logout_csrf,
            )
            self.send_bytes(HTTPStatus.NOT_FOUND, "text/html; charset=utf-8", body)
            return

        if target.suffix == ".svg":
            self.send_bytes(HTTPStatus.OK, "image/svg+xml; charset=utf-8", target.read_bytes())
            return

        if target.suffix != ".md":
            self.send_bytes(HTTPStatus.FORBIDDEN, "text/plain; charset=utf-8", b"Forbidden file type")
            return

        rel_web = "/" + target.relative_to(self.docs_root).as_posix()
        active = "/" if rel_web == "/c4/README.md" else rel_web
        web_dir = posixpath.dirname(rel_web)
        md_raw = target.read_text(encoding="utf-8")
        rendered = render_markdown(md_raw, web_dir, base_path=self.base_path)
        title = target.stem
        self.send_bytes(
            HTTPStatus.OK,
            "text/html; charset=utf-8",
            build_page(
                title,
                rendered,
                active,
                base_path=self.base_path,
                badge_text=self.badge_text(),
                logout_csrf_token=logout_csrf,
            ),
        )

    def do_POST(self) -> None:
        if self.auth_manager is None:
            self.send_bytes(HTTPStatus.NOT_FOUND, "text/plain; charset=utf-8", b"Not Found")
            return

        req_path = self._strip_base_path(urlparse(self.path).path)
        if req_path is None:
            self.send_bytes(HTTPStatus.NOT_FOUND, "text/plain; charset=utf-8", b"Not Found")
            return

        if req_path == "/login":
            form = self._read_form_body()
            if form is None:
                return

            csrf_token = form.get("csrf_token", [""])[0]
            if not self.auth_manager.validate_csrf_token(csrf_token, expected_binding="login"):
                self.send_bytes(
                    HTTPStatus.FORBIDDEN,
                    "text/plain; charset=utf-8",
                    b"Invalid or expired CSRF token.",
                )
                return

            client_ip = self.client_address[0]
            if self.auth_manager.is_rate_limited(client_ip):
                self.send_bytes(
                    HTTPStatus.TOO_MANY_REQUESTS,
                    "text/plain; charset=utf-8",
                    b"Too many failed login attempts. Try again later.",
                    extra_headers=[("Retry-After", str(LOGIN_RATE_LIMIT_WINDOW_SECONDS))],
                )
                return

            username = form.get("username", [""])[0]
            password = form.get("password", [""])[0]
            if not self.auth_manager.verify_credentials(username, password):
                self.auth_manager.record_login_failure(client_ip)
                fresh_csrf = self.auth_manager.issue_csrf_token(binding="login")
                body = build_login_page(
                    fresh_csrf,
                    base_path=self.base_path,
                    error_message="Invalid username or password.",
                    badge_text=self.badge_text(),
                )
                self.send_bytes(HTTPStatus.UNAUTHORIZED, "text/html; charset=utf-8", body)
                return

            self.auth_manager.clear_login_failures(client_ip)
            raw_token, _ = self.auth_manager.create_session()
            self.send_redirect(
                self._app_path("/"),
                extra_headers=[("Set-Cookie", self.auth_manager.format_session_cookie(raw_token))],
            )
            return

        if req_path == "/logout":
            form = self._read_form_body()
            if form is None:
                return

            raw_cookie = self._extract_session_cookie()
            session_digest = self.auth_manager.validate_session(raw_cookie)
            if session_digest is None:
                self.send_redirect(
                    self._app_path("/login"),
                    extra_headers=[("Set-Cookie", self.auth_manager.format_clear_cookie())],
                )
                return

            csrf_token = form.get("csrf_token", [""])[0]
            if not self.auth_manager.validate_csrf_token(
                csrf_token, expected_binding=f"logout:{session_digest}"
            ):
                self.send_bytes(
                    HTTPStatus.FORBIDDEN,
                    "text/plain; charset=utf-8",
                    b"Invalid or expired CSRF token.",
                )
                return

            self.auth_manager.revoke_session(raw_cookie)
            self.send_redirect(
                self._app_path("/login"),
                extra_headers=[("Set-Cookie", self.auth_manager.format_clear_cookie())],
            )
            return

        self.send_bytes(HTTPStatus.NOT_FOUND, "text/plain; charset=utf-8", b"Not Found")


def _run_hash_password_cli(fmt: str = "dollar") -> int:
    password = os.environ.get("DOCS_AUTH_PASSWORD", "")
    if not password:
        try:
            password = getpass.getpass("Docs password (min 12 chars): ")
            if sys.stdin.isatty():
                confirm = getpass.getpass("Confirm password: ")
                if not hmac.compare_digest(password, confirm):
                    sys.stderr.write("Passwords do not match.\n")
                    return 2
        except (EOFError, KeyboardInterrupt):
            sys.stderr.write("\nAborted.\n")
            return 2

    sep = ":" if fmt == "colon" else "$"
    try:
        encoded = hash_password(password, sep=sep)
    except ValueError as exc:
        sys.stderr.write(f"Error: {exc}\n")
        return 2

    sys.stdout.write(f"{encoded}\n")
    return 0


def build_auth_manager_from_env(*, require_auth: bool, secure_cookies: bool) -> AuthManager | None:
    raw_user = os.environ.get("DOCS_AUTH_USER", "")
    raw_hash = os.environ.get("DOCS_AUTH_PASSWORD_HASH", "").strip()
    raw_password = os.environ.get("DOCS_AUTH_PASSWORD", "")

    auth_requested = require_auth or bool(raw_user) or bool(raw_hash) or bool(raw_password)
    if not auth_requested:
        return None

    username = validate_username(raw_user)
    if raw_hash:
        parse_scrypt_hash(raw_hash)
        password_hash = raw_hash
    elif raw_password:
        password_hash = hash_password(raw_password)
    else:
        raise ValueError(
            "Authentication required: set DOCS_AUTH_USER and DOCS_AUTH_PASSWORD_HASH "
            "(or DOCS_AUTH_PASSWORD >= 12 characters)."
        )

    return AuthManager(username=username, password_hash=password_hash, secure_cookies=secure_cookies)


def create_server(
    *,
    host: str,
    port: int,
    docs_root: Path,
    allow_non_loopback: bool = False,
    require_auth: bool = False,
    tls_cert: str = "",
    tls_key: str = "",
    behind_tls_proxy: bool = False,
    base_path: str = "",
) -> tuple[ThreadingHTTPServer, AuthManager | None, bool, bool]:
    normalized_base = normalize_base_path(base_path)
    non_loopback = not is_loopback_host(host)
    if non_loopback and not allow_non_loopback:
        raise ValueError(
            f"Refusing to bind docs server to non-loopback host {host!r} without --allow-non-loopback."
        )

    cert_path = tls_cert.strip()
    key_path = tls_key.strip()
    if bool(cert_path) != bool(key_path):
        raise ValueError("Both --tls-cert and --tls-key must be provided together.")

    has_direct_tls = bool(cert_path and key_path)
    tls_active = has_direct_tls or behind_tls_proxy

    if non_loopback and not tls_active:
        raise ValueError(
            f"Refusing to expose docs server on non-loopback host {host!r} without TLS "
            "(--tls-cert/--tls-key) or explicit --behind-tls-proxy."
        )

    auth_manager = build_auth_manager_from_env(
        require_auth=require_auth or non_loopback,
        secure_cookies=tls_active,
    )

    if has_direct_tls:
        if not Path(cert_path).is_file() or not Path(key_path).is_file():
            raise ValueError("TLS certificate or private key file does not exist.")
        ssl_ctx = ssl.SSLContext(ssl.PROTOCOL_TLS_SERVER)
        ssl_ctx.minimum_version = ssl.TLSVersion.TLSv1_2
        ssl_ctx.load_cert_chain(certfile=cert_path, keyfile=key_path)
    else:
        ssl_ctx = None

    handler_cls = partial(
        DocsHandler,
        docs_root=docs_root,
        auth_manager=auth_manager,
        tls_active=tls_active,
        base_path=normalized_base,
    )
    server = ThreadingHTTPServer((host, port), handler_cls)
    if ssl_ctx is not None:
        try:
            server.socket = ssl_ctx.wrap_socket(server.socket, server_side=True)
        except Exception:
            server.server_close()
            raise

    return server, auth_manager, has_direct_tls, tls_active


def main() -> int:
    parser = argparse.ArgumentParser(description="Serve BidPulse C4 & UML docs safely.")
    parser.add_argument("--host", default="127.0.0.1", help="Bind address (default: 127.0.0.1)")
    parser.add_argument("--port", type=int, default=8088, help="Port number (default: 8088)")
    parser.add_argument(
        "--allow-non-loopback",
        action="store_true",
        help="Allow binding to a non-loopback address (requires auth + TLS or --behind-tls-proxy)",
    )
    parser.add_argument(
        "--require-auth",
        action="store_true",
        help="Require separate docs credentials even on loopback (auto-enabled if DOCS_AUTH_USER is set)",
    )
    parser.add_argument(
        "--tls-cert",
        default=os.environ.get("DOCS_TLS_CERT_FILE", ""),
        help="Path to TLS certificate PEM file (env: DOCS_TLS_CERT_FILE)",
    )
    parser.add_argument(
        "--tls-key",
        default=os.environ.get("DOCS_TLS_KEY_FILE", ""),
        help="Path to TLS private key PEM file (env: DOCS_TLS_KEY_FILE)",
    )
    parser.add_argument(
        "--behind-tls-proxy",
        action="store_true",
        help="Server runs behind a TLS-terminating reverse proxy; enables Secure cookies and HSTS",
    )
    parser.add_argument(
        "--base-path",
        default=os.environ.get("DOCS_BASE_PATH", ""),
        help="Optional URL prefix such as /docs when mounted under a main site path (env: DOCS_BASE_PATH)",
    )
    parser.add_argument(
        "--hash-password",
        action="store_true",
        help="Print a salted scrypt hash for DOCS_AUTH_PASSWORD_HASH and exit",
    )
    parser.add_argument(
        "--format",
        choices=("dollar", "colon"),
        default="dollar",
        help="Output delimiter for --hash-password ('colon' avoids Docker Compose $ interpolation)",
    )
    args = parser.parse_args()

    if args.hash_password:
        return _run_hash_password_cli(args.format)

    repo_root = Path(__file__).resolve().parents[2]
    docs_root = (repo_root / "docs").resolve()
    if not docs_root.is_dir():
        sys.stderr.write(f"Docs directory not found: {docs_root}\n")
        return 1

    try:
        server, auth_manager, has_direct_tls, tls_active = create_server(
            host=args.host,
            port=args.port,
            docs_root=docs_root,
            allow_non_loopback=args.allow_non_loopback,
            require_auth=args.require_auth,
            tls_cert=args.tls_cert,
            tls_key=args.tls_key,
            behind_tls_proxy=args.behind_tls_proxy,
            base_path=args.base_path,
        )
    except (ValueError, OSError, ssl.SSLError) as exc:
        sys.stderr.write(f"{exc}\n")
        return 2

    def handle_sig(_signum: int, _frame: object) -> None:
        # Offload shutdown to avoid deadlocking serve_forever() on the signal thread.
        threading.Thread(target=server.shutdown, daemon=True).start()

    signal.signal(signal.SIGTERM, handle_sig)
    signal.signal(signal.SIGINT, handle_sig)

    scheme = "https" if has_direct_tls else "http"
    mode = "auth" if auth_manager is not None else "open-loopback"
    if tls_active and not has_direct_tls:
        mode = f"{mode}+tls-proxy"
    base_suffix = with_base_path(normalize_base_path(args.base_path), "/")
    bound_port = server.server_address[1]
    sys.stdout.write(
        f"BidPulse C4 Docs serving cleanly at {scheme}://{args.host}:{bound_port}{base_suffix} ({mode})\n"
    )
    sys.stdout.flush()
    try:
        server.serve_forever()
    finally:
        server.server_close()
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
