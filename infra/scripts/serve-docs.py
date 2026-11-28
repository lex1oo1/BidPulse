#!/usr/bin/env python3
"""
Hardened, loopback-only local documentation preview server for BidPulse `docs/`.

Security controls:
- Binds strictly to loopback addresses unless --allow-non-loopback is passed.
- Resolves every path cleanly inside the canonical `docs/` root (no traversal,
  no dotfiles, no symlink escape).
- Escapes all Markdown text with html.escape before rendering and strips unsafe
  link schemes (`javascript:`, `data:`, etc.).
- Sets strict response headers (`Content-Security-Policy` with `script-src 'none'`,
  `X-Frame-Options: DENY`, `X-Content-Type-Options: nosniff`, `Referrer-Policy: no-referrer`,
  `Cache-Control: no-store`).
"""

from __future__ import annotations

import argparse
import html
import ipaddress
import posixpath
import re
import signal
import sys
from functools import partial
from http import HTTPStatus
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
from pathlib import Path
from urllib.parse import unquote, urlparse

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


def is_loopback_host(host: str) -> bool:
    if host.lower() == "localhost":
        return True
    try:
        return ipaddress.ip_address(host).is_loopback
    except ValueError:
        return False


def sanitize_href(raw_url: str, current_web_dir: str) -> str | None:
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
    return f"{joined}#{parsed.fragment}" if parsed.fragment else joined


def format_inline(text: str, current_web_dir: str) -> str:
    tokens: list[str] = []

    def stash(html_fragment: str) -> str:
        idx = len(tokens)
        tokens.append(html_fragment)
        return f"\x00TOK{idx}\x00"

    def replace_code(match: re.Match[str]) -> str:
        return stash(f"<code>{html.escape(match.group(1))}</code>")

    def replace_link(match: re.Match[str]) -> str:
        is_img, label, raw_target = match.group(1), match.group(2), match.group(3)
        safe_url = sanitize_href(raw_target, current_web_dir)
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


def render_markdown(md_text: str, current_web_dir: str) -> str:
    lines = md_text.splitlines()
    out: list[str] = []
    i = 0
    in_list: str | None = None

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
            out.append(f"<h{level}>{format_inline(heading_match.group(2), current_web_dir)}</h{level}>")
            i += 1
            continue

        if stripped.startswith("|") and i + 1 < len(lines) and re.match(r"^\|[\s:|-]+\|?$", lines[i + 1].strip()):
            close_list()
            headers = [c.strip() for c in stripped.strip("|").split("|")]
            out.append("<table><thead><tr>")
            for h_cell in headers:
                out.append(f"<th>{format_inline(h_cell, current_web_dir)}</th>")
            out.append("</tr></thead><tbody>")
            i += 2
            while i < len(lines) and lines[i].strip().startswith("|"):
                row_cells = [c.strip() for c in lines[i].strip().strip("|").split("|")]
                out.append("<tr>")
                for cell in row_cells:
                    out.append(f"<td>{format_inline(cell, current_web_dir)}</td>")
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
            out.append(f"<blockquote>{format_inline(' '.join(quote_lines), current_web_dir)}</blockquote>")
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
            out.append(f"<li>{format_inline(content, current_web_dir)}</li>")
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
        out.append(f"<p>{format_inline(' '.join(para_lines), current_web_dir)}</p>")

    close_list()
    return "\n".join(out)


def build_page(title: str, body_html: str, active_path: str) -> bytes:
    nav_links = []
    for label, href in NAV_ITEMS:
        cls = ' class="active"' if active_path == href else ""
        nav_links.append(f'<a href="{href}"{cls}>{html.escape(label)}</a>')

    comp_links = []
    for label, href in COMPANION_ITEMS:
        cls = ' class="active"' if active_path == href else ""
        comp_links.append(f'<a href="{href}"{cls}>{html.escape(label)}</a>')

    doc = f"""<!DOCTYPE html>
<html lang="en">
<head>
  <meta charset="utf-8" />
  <meta name="viewport" content="width=device-width, initial-scale=1" />
  <title>{html.escape(title)} — BidPulse C4 Docs</title>
  <link rel="stylesheet" href="/static/style.css" />
</head>
<body>
  <nav class="sidebar" aria-label="Architecture navigation">
    <h2>BidPulse C4 + UML</h2>
    <div class="group">C4 Abstraction Layers</div>
    {"".join(nav_links)}
    <div class="group">Reference Docs</div>
    {"".join(comp_links)}
    <div class="badge">Loopback Only • CSP script-src 'none'</div>
  </nav>
  <main>
    {body_html}
  </main>
</body>
</html>
"""
    return doc.encode("utf-8")


class DocsHandler(BaseHTTPRequestHandler):
    def __init__(self, *args: object, docs_root: Path, **kwargs: object) -> None:
        self.docs_root = docs_root.resolve()
        super().__init__(*args, **kwargs)

    def log_message(self, format: str, *args: object) -> None:
        sys.stderr.write(f"[docs-server] {self.address_string()} - {format % args}\n")

    def send_security_headers(self) -> None:
        self.send_header(
            "Content-Security-Policy",
            "default-src 'self'; script-src 'none'; style-src 'self'; img-src 'self'; "
            "object-src 'none'; base-uri 'self'; frame-ancestors 'none'",
        )
        self.send_header("X-Content-Type-Options", "nosniff")
        self.send_header("X-Frame-Options", "DENY")
        self.send_header("Referrer-Policy", "no-referrer")
        self.send_header("Cache-Control", "no-store")

    def send_bytes(self, status: HTTPStatus, content_type: str, payload: bytes) -> None:
        self.send_response(status)
        self.send_header("Content-Type", content_type)
        self.send_header("Content-Length", str(len(payload)))
        self.send_security_headers()
        self.end_headers()
        if self.command != "HEAD":
            self.wfile.write(payload)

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
        req_path = parsed.path

        if req_path == "/static/style.css":
            self.send_bytes(HTTPStatus.OK, "text/css; charset=utf-8", SAFE_CSS.encode("utf-8"))
            return

        if req_path == "/healthz":
            self.send_bytes(HTTPStatus.OK, "application/json; charset=utf-8", b'{"status":"ok"}')
            return

        target = self.resolve_safe_doc_file(req_path)
        if target is None:
            body = build_page("Not Found", "<h1>404 Not Found</h1><p>Document not found.</p>", "/")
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
        rendered = render_markdown(md_raw, web_dir)
        title = target.stem
        self.send_bytes(HTTPStatus.OK, "text/html; charset=utf-8", build_page(title, rendered, active))


def main() -> int:
    parser = argparse.ArgumentParser(description="Serve BidPulse C4 & UML docs safely on loopback.")
    parser.add_argument("--host", default="127.0.0.1", help="Bind address (default: 127.0.0.1)")
    parser.add_argument("--port", type=int, default=8088, help="Port number (default: 8088)")
    parser.add_argument(
        "--allow-non-loopback",
        action="store_true",
        help="Required to bind to a non-loopback address (NOT recommended for public exposure)",
    )
    args = parser.parse_args()

    if not is_loopback_host(args.host) and not args.allow_non_loopback:
        sys.stderr.write(
            f"Refusing to bind docs server to non-loopback host {args.host!r} without --allow-non-loopback.\n"
        )
        return 2

    repo_root = Path(__file__).resolve().parents[2]
    docs_root = (repo_root / "docs").resolve()
    if not docs_root.is_dir():
        sys.stderr.write(f"Docs directory not found: {docs_root}\n")
        return 1

    handler_cls = partial(DocsHandler, docs_root=docs_root)
    server = ThreadingHTTPServer((args.host, args.port), handler_cls)

    def handle_sig(_signum: int, _frame: object) -> None:
        server.shutdown()

    signal.signal(signal.SIGTERM, handle_sig)
    signal.signal(signal.SIGINT, handle_sig)

    sys.stdout.write(f"BidPulse C4 Docs serving cleanly at http://{args.host}:{args.port}/\n")
    sys.stdout.flush()
    try:
        server.serve_forever()
    finally:
        server.server_close()
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
