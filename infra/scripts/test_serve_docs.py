#!/usr/bin/env python3
"""Security and regression tests for infra/scripts/serve-docs.py (loopback 127.0.0.1 only)."""

from __future__ import annotations

import base64
import hashlib
from http.client import HTTPConnection
import importlib.util
import os
from pathlib import Path
import re
import subprocess
import sys
import threading
import unittest
from urllib.parse import urlencode

SCRIPT_PATH = Path(__file__).resolve().with_name("serve-docs.py")
REPO_ROOT = SCRIPT_PATH.parents[2]
DOCS_ROOT = (REPO_ROOT / "docs").resolve()

SPEC = importlib.util.spec_from_file_location("serve_docs", SCRIPT_PATH)
assert SPEC is not None and SPEC.loader is not None
serve_docs = importlib.util.module_from_spec(SPEC)
sys.modules["serve_docs"] = serve_docs
SPEC.loader.exec_module(serve_docs)

CSRF_INPUT_RE = re.compile(r'<input type="hidden" name="csrf_token" value="([^"]+)"')


class ScryptAndCliFailClosedTests(unittest.TestCase):
    def setUp(self) -> None:
        self._env_backup = {
            k: os.environ.get(k)
            for k in (
                "DOCS_AUTH_USER",
                "DOCS_AUTH_PASSWORD_HASH",
                "DOCS_AUTH_PASSWORD",
                "DOCS_TLS_CERT_FILE",
                "DOCS_TLS_KEY_FILE",
            )
        }
        for k in self._env_backup:
            os.environ.pop(k, None)

    def tearDown(self) -> None:
        for k, val in self._env_backup.items():
            if val is None:
                os.environ.pop(k, None)
            else:
                os.environ[k] = val

    def test_scrypt_hash_and_verify(self) -> None:
        pw = "correct-horse-battery-staple"
        encoded = serve_docs.hash_password(pw)
        self.assertTrue(encoded.startswith("scrypt$16384$8$1$"))
        self.assertTrue(serve_docs.verify_password(pw, encoded))
        self.assertFalse(serve_docs.verify_password("wrong-password-1234", encoded))

        with self.assertRaises(ValueError):
            serve_docs.hash_password("short")
        with self.assertRaises(ValueError):
            serve_docs.parse_scrypt_hash("bcrypt$10$abc$def")
        with self.assertRaises(ValueError):
            # Reject excessive N=131072 (> 65536 safety bound)
            salt = base64.b64encode(b"0123456789abcdef").decode("ascii")
            digest = base64.b64encode(b"0" * 32).decode("ascii")
            serve_docs.parse_scrypt_hash(f"scrypt$131072$8$1${salt}${digest}")

    def test_non_loopback_requires_allow_flag(self) -> None:
        with self.assertRaises(ValueError):
            serve_docs.create_server(
                host="0.0.0.0",
                port=0,
                docs_root=DOCS_ROOT,
                allow_non_loopback=False,
                behind_tls_proxy=True,
            )

        proc = subprocess.run(
            [sys.executable, "-B", str(SCRIPT_PATH), "--host", "0.0.0.0", "--port", "0"],
            capture_output=True,
            text=True,
            timeout=10,
        )
        self.assertEqual(proc.returncode, 2)
        self.assertIn("--allow-non-loopback", proc.stderr)

    def test_non_loopback_requires_tls_or_proxy(self) -> None:
        os.environ["DOCS_AUTH_USER"] = "docs-user"
        os.environ["DOCS_AUTH_PASSWORD_HASH"] = serve_docs.hash_password("strong-pass-12345")
        with self.assertRaises(ValueError) as ctx:
            serve_docs.create_server(
                host="0.0.0.0",
                port=0,
                docs_root=DOCS_ROOT,
                allow_non_loopback=True,
                behind_tls_proxy=False,
            )
        self.assertIn("TLS", str(ctx.exception))

    def test_non_loopback_requires_credentials(self) -> None:
        with self.assertRaises(ValueError) as ctx:
            serve_docs.create_server(
                host="0.0.0.0",
                port=0,
                docs_root=DOCS_ROOT,
                allow_non_loopback=True,
                behind_tls_proxy=True,
            )
        self.assertIn("DOCS_AUTH_USER", str(ctx.exception))

    def test_tls_cert_and_key_must_be_paired(self) -> None:
        os.environ["DOCS_AUTH_USER"] = "docs-user"
        os.environ["DOCS_AUTH_PASSWORD_HASH"] = serve_docs.hash_password("strong-pass-12345")
        with self.assertRaises(ValueError):
            serve_docs.create_server(
                host="127.0.0.1",
                port=0,
                docs_root=DOCS_ROOT,
                tls_cert="/tmp/nonexistent-cert.pem",
                tls_key="",
            )

    def test_short_fallback_password_rejected(self) -> None:
        os.environ["DOCS_AUTH_USER"] = "docs-user"
        os.environ["DOCS_AUTH_PASSWORD"] = "too-short"
        with self.assertRaises(ValueError):
            serve_docs.create_server(
                host="127.0.0.1",
                port=0,
                docs_root=DOCS_ROOT,
                require_auth=True,
            )

    def test_hash_password_cli(self) -> None:
        env = dict(os.environ)
        env["DOCS_AUTH_PASSWORD"] = "valid-long-docs-password"
        proc = subprocess.run(
            [sys.executable, "-B", str(SCRIPT_PATH), "--hash-password"],
            env=env,
            capture_output=True,
            text=True,
            timeout=10,
        )
        self.assertEqual(proc.returncode, 0, msg=proc.stderr)
        output_hash = proc.stdout.strip()
        self.assertTrue(serve_docs.verify_password("valid-long-docs-password", output_hash))

    def test_colon_scrypt_hash_and_cli_format(self) -> None:
        pw = "compose-safe-long-password!"
        encoded = serve_docs.hash_password(pw, sep=":")
        self.assertTrue(encoded.startswith("scrypt:16384:8:1:"))
        self.assertNotIn("$", encoded)
        self.assertTrue(serve_docs.verify_password(pw, encoded))
        self.assertFalse(serve_docs.verify_password("wrong-pass-word-123", encoded))

        env = dict(os.environ)
        env["DOCS_AUTH_PASSWORD"] = pw
        proc = subprocess.run(
            [sys.executable, "-B", str(SCRIPT_PATH), "--hash-password", "--format", "colon"],
            env=env,
            capture_output=True,
            text=True,
            timeout=10,
        )
        self.assertEqual(proc.returncode, 0, msg=proc.stderr)
        cli_hash = proc.stdout.strip()
        self.assertNotIn("$", cli_hash)
        self.assertTrue(cli_hash.startswith("scrypt:"))
        self.assertTrue(serve_docs.verify_password(pw, cli_hash))

    def test_normalize_base_path_validation(self) -> None:
        self.assertEqual(serve_docs.normalize_base_path(""), "")
        self.assertEqual(serve_docs.normalize_base_path("/"), "")
        self.assertEqual(serve_docs.normalize_base_path("/docs"), "/docs")
        self.assertEqual(serve_docs.normalize_base_path("/docs/"), "/docs")
        self.assertEqual(serve_docs.normalize_base_path("/team-docs_v1/"), "/team-docs_v1")

        for invalid in ("docs", "/docs/../etc", "/docs a", "//", "/docs?x=1"):
            with self.assertRaises(ValueError, msg=f"Expected ValueError for {invalid!r}"):
                serve_docs.normalize_base_path(invalid)


class AuthenticatedDocsServerTests(unittest.TestCase):
    USER = "docs-reviewer"
    PASSWORD = "separate-docs-secret-password!"

    def setUp(self) -> None:
        self._env_backup = {
            k: os.environ.get(k)
            for k in (
                "DOCS_AUTH_USER",
                "DOCS_AUTH_PASSWORD_HASH",
                "DOCS_AUTH_PASSWORD",
                "DOCS_TLS_CERT_FILE",
                "DOCS_TLS_KEY_FILE",
            )
        }
        os.environ.pop("DOCS_AUTH_PASSWORD", None)
        os.environ.pop("DOCS_TLS_CERT_FILE", None)
        os.environ.pop("DOCS_TLS_KEY_FILE", None)
        # Use faster scrypt N=1024 in HTTP integration tests while keeping production N=16384 in CLI tests.
        os.environ["DOCS_AUTH_USER"] = self.USER
        os.environ["DOCS_AUTH_PASSWORD_HASH"] = serve_docs.hash_password(self.PASSWORD, n=1024, r=8, p=1)
        self.server = None
        self.thread = None

    def tearDown(self) -> None:
        if self.server is not None:
            self.server.shutdown()
            self.server.server_close()
        if self.thread is not None:
            self.thread.join(timeout=3)
        for k, val in self._env_backup.items():
            if val is None:
                os.environ.pop(k, None)
            else:
                os.environ[k] = val

    def _start_server(self, *, behind_tls_proxy: bool, base_path: str = "") -> int:
        # Strict loopback bind only (127.0.0.1:0).
        server, _, _, _ = serve_docs.create_server(
            host="127.0.0.1",
            port=0,
            docs_root=DOCS_ROOT,
            require_auth=True,
            behind_tls_proxy=behind_tls_proxy,
            base_path=base_path,
        )
        self.server = server
        self.thread = threading.Thread(target=server.serve_forever, daemon=True)
        self.thread.start()
        return int(server.server_address[1])

    def _request(
        self,
        port: int,
        method: str,
        path: str,
        *,
        headers: dict[str, str] | None = None,
        body: bytes | None = None,
    ) -> tuple[int, dict[str, str], bytes]:
        conn = HTTPConnection("127.0.0.1", port, timeout=5)
        try:
            conn.request(method, path, body=body, headers=headers or {})
            resp = conn.getresponse()
            resp_body = resp.read()
            resp_headers = {k.lower(): v for k, v in resp.getheaders()}
            return resp.status, resp_headers, resp_body
        finally:
            conn.close()

    def _extract_csrf(self, html_bytes: bytes) -> str:
        m = CSRF_INPUT_RE.search(html_bytes.decode("utf-8"))
        self.assertIsNotNone(m, "Expected csrf_token hidden input in HTML form")
        assert m is not None
        return m.group(1)

    def test_public_endpoints_and_unauth_responses(self) -> None:
        port = self._start_server(behind_tls_proxy=True)

        status, hdrs, body = self._request(port, "GET", "/healthz")
        self.assertEqual(status, 200)
        self.assertIn(b'"ok"', body)
        self.assertEqual(hdrs.get("x-frame-options"), "DENY")
        self.assertEqual(hdrs.get("x-content-type-options"), "nosniff")
        self.assertEqual(hdrs.get("cache-control"), "no-store")
        self.assertIn("script-src 'none'", hdrs.get("content-security-policy", ""))
        self.assertIn("form-action 'self'", hdrs.get("content-security-policy", ""))
        self.assertEqual(
            hdrs.get("strict-transport-security"),
            "max-age=63072000; includeSubDomains",
        )

        status, _, css_body = self._request(port, "GET", "/static/style.css")
        self.assertEqual(status, 200)
        self.assertIn(b"nav.sidebar", css_body)

        status, hdrs, _ = self._request(port, "GET", "/", headers={"Accept": "text/html"})
        self.assertEqual(status, 303)
        self.assertEqual(hdrs.get("location"), "/login")

        status, hdrs, _ = self._request(port, "GET", "/")
        self.assertEqual(status, 401)
        self.assertEqual(hdrs.get("www-authenticate"), 'Basic realm="BidPulse Docs"')

    def test_login_session_cookie_docs_logout_and_csrf(self) -> None:
        port = self._start_server(behind_tls_proxy=True)

        status, _, login_html = self._request(port, "GET", "/login")
        self.assertEqual(status, 200)
        self.assertNotIn(b"<script", login_html.lower())
        csrf_token = self._extract_csrf(login_html)

        # Missing CSRF must fail closed with 403
        bad_payload = urlencode({"username": self.USER, "password": self.PASSWORD}).encode("utf-8")
        status, _, _ = self._request(
            port,
            "POST",
            "/login",
            headers={"Content-Type": "application/x-www-form-urlencoded"},
            body=bad_payload,
        )
        self.assertEqual(status, 403)

        # Valid CSRF + valid credentials -> 303 / with __Host- Secure HttpOnly SameSite=Strict cookie
        ok_payload = urlencode(
            {"csrf_token": csrf_token, "username": self.USER, "password": self.PASSWORD}
        ).encode("utf-8")
        status, hdrs, _ = self._request(
            port,
            "POST",
            "/login",
            headers={"Content-Type": "application/x-www-form-urlencoded"},
            body=ok_payload,
        )
        self.assertEqual(status, 303)
        self.assertEqual(hdrs.get("location"), "/")
        set_cookie = hdrs.get("set-cookie", "")
        self.assertTrue(set_cookie.startswith("__Host-bidpulse_docs_session="))
        self.assertIn("HttpOnly", set_cookie)
        self.assertIn("Secure", set_cookie)
        self.assertIn("SameSite=Strict", set_cookie)
        self.assertIn("Path=/", set_cookie)

        cookie_pair = set_cookie.split(";", 1)[0]

        # Authenticated GET / succeeds and includes logout form + CSRF token
        status, _, docs_html = self._request(port, "GET", "/", headers={"Cookie": cookie_pair})
        self.assertEqual(status, 200)
        self.assertIn(b"BidPulse", docs_html)
        logout_csrf = self._extract_csrf(docs_html)

        # Path traversal remains blocked when authenticated
        for traversal in ("/../AGENTS.md", "/%2e%2e/Makefile", "/.git/config"):
            status, _, _ = self._request(port, "GET", traversal, headers={"Cookie": cookie_pair})
            self.assertEqual(status, 404, msg=f"Expected 404 for {traversal}")

        # Already authenticated GET /login redirects to /
        status, _, login_html_2 = self._request(
            port, "GET", "/login", headers={"Cookie": cookie_pair, "Accept": "text/html"}
        )
        self.assertEqual(status, 303)
        self.assertEqual(len(login_html_2), 0)

        # Login CSRF token from an unauthenticated GET /login must fail on POST /logout (403)
        _, _, fresh_login_html = self._request(port, "GET", "/login")
        login_csrf_only = self._extract_csrf(fresh_login_html)
        status, _, _ = self._request(
            port,
            "POST",
            "/logout",
            headers={
                "Cookie": cookie_pair,
                "Content-Type": "application/x-www-form-urlencoded",
            },
            body=urlencode({"csrf_token": login_csrf_only}).encode("utf-8"),
        )
        self.assertEqual(status, 403)

        # Forged logout CSRF -> 403
        status, _, _ = self._request(
            port,
            "POST",
            "/logout",
            headers={
                "Cookie": cookie_pair,
                "Content-Type": "application/x-www-form-urlencoded",
            },
            body=urlencode({"csrf_token": "forged-token"}).encode("utf-8"),
        )
        self.assertEqual(status, 403)

        # Valid logout -> 303 /login + clears cookie + revokes session in AuthManager
        status, hdrs, _ = self._request(
            port,
            "POST",
            "/logout",
            headers={
                "Cookie": cookie_pair,
                "Content-Type": "application/x-www-form-urlencoded",
            },
            body=urlencode({"csrf_token": logout_csrf}).encode("utf-8"),
        )
        self.assertEqual(status, 303)
        self.assertEqual(hdrs.get("location"), "/login")
        self.assertIn("Max-Age=0", hdrs.get("set-cookie", ""))

        # Reusing revoked cookie fails closed
        status, _, _ = self._request(
            port, "GET", "/", headers={"Cookie": cookie_pair, "Accept": "text/html"}
        )
        self.assertEqual(status, 303)

    def test_loopback_auth_without_tls_uses_non_host_cookie_and_no_hsts(self) -> None:
        port = self._start_server(behind_tls_proxy=False)

        status, hdrs, login_html = self._request(port, "GET", "/login")
        self.assertEqual(status, 200)
        self.assertNotIn("strict-transport-security", hdrs)
        csrf_token = self._extract_csrf(login_html)

        payload = urlencode(
            {"csrf_token": csrf_token, "username": self.USER, "password": self.PASSWORD}
        ).encode("utf-8")
        status, hdrs, _ = self._request(
            port,
            "POST",
            "/login",
            headers={"Content-Type": "application/x-www-form-urlencoded"},
            body=payload,
        )
        self.assertEqual(status, 303)
        set_cookie = hdrs.get("set-cookie", "")
        self.assertTrue(set_cookie.startswith("bidpulse_docs_session="))
        self.assertNotIn("Secure", set_cookie)
        self.assertIn("HttpOnly", set_cookie)
        self.assertIn("SameSite=Strict", set_cookie)

    def test_wrong_credentials_rate_limit_and_oversized_body(self) -> None:
        port = self._start_server(behind_tls_proxy=False)

        # Oversized body (>4096 bytes) -> 413
        oversized = b"csrf_token=x&username=u&password=" + (b"a" * 5000)
        status, _, _ = self._request(
            port,
            "POST",
            "/login",
            headers={"Content-Type": "application/x-www-form-urlencoded"},
            body=oversized,
        )
        self.assertEqual(status, 413)

        # 5 wrong login attempts return 401; 6th returns 429 with Retry-After: 60
        for attempt in range(5):
            status, _, login_html = self._request(port, "GET", "/login")
            self.assertEqual(status, 200)
            csrf_token = self._extract_csrf(login_html)
            bad_pw = urlencode(
                {"csrf_token": csrf_token, "username": self.USER, "password": f"wrong-pass-{attempt}"}
            ).encode("utf-8")
            status, _, err_html = self._request(
                port,
                "POST",
                "/login",
                headers={"Content-Type": "application/x-www-form-urlencoded"},
                body=bad_pw,
            )
            self.assertEqual(status, 401)
            self.assertIn(b"Invalid username or password.", err_html)

        status, _, login_html = self._request(port, "GET", "/login")
        csrf_token = self._extract_csrf(login_html)
        blocked_attempt = urlencode(
            {"csrf_token": csrf_token, "username": self.USER, "password": self.PASSWORD}
        ).encode("utf-8")
        status, hdrs, _ = self._request(
            port,
            "POST",
            "/login",
            headers={"Content-Type": "application/x-www-form-urlencoded"},
            body=blocked_attempt,
        )
        self.assertEqual(status, 429)
        self.assertEqual(hdrs.get("retry-after"), "60")

    def test_basic_auth_allows_valid_and_rejects_invalid(self) -> None:
        port = self._start_server(behind_tls_proxy=True)

        bad_token = base64.b64encode(f"{self.USER}:bad-secret".encode("utf-8")).decode("ascii")
        status, hdrs, _ = self._request(
            port, "GET", "/", headers={"Authorization": f"Basic {bad_token}"}
        )
        self.assertEqual(status, 401)
        self.assertEqual(hdrs.get("www-authenticate"), 'Basic realm="BidPulse Docs"')

        good_token = base64.b64encode(f"{self.USER}:{self.PASSWORD}".encode("utf-8")).decode("ascii")
        status, _, body = self._request(
            port,
            "GET",
            "/c4/01-system-context.md",
            headers={"Authorization": f"Basic {good_token}"},
        )
        self.assertEqual(status, 200)
        self.assertIn(b"System Context", body)
        self.assertNotIn(b'action="/logout"', body)

    def test_session_hashes_raw_tokens(self) -> None:
        auth = serve_docs.AuthManager(
            self.USER,
            os.environ["DOCS_AUTH_PASSWORD_HASH"],
            secure_cookies=True,
        )
        raw_token, digest = auth.create_session()
        expected_digest = hashlib.sha256(raw_token.encode("utf-8")).hexdigest()
        self.assertEqual(digest, expected_digest)
        self.assertNotIn(raw_token, auth._sessions)
        self.assertIn(digest, auth._sessions)

    def test_base_path_routing_auth_links_and_logout(self) -> None:
        port = self._start_server(behind_tls_proxy=True, base_path="/docs")

        # Healthcheck stays available at /healthz regardless of DOCS_BASE_PATH
        status, _, body = self._request(port, "GET", "/healthz")
        self.assertEqual(status, 200)
        self.assertIn(b'"ok"', body)

        # Requests outside /docs fail closed with 404
        status, _, _ = self._request(port, "GET", "/", headers={"Accept": "text/html"})
        self.assertEqual(status, 404)

        # Unauthenticated browser request under /docs redirects to /docs/login
        status, hdrs, _ = self._request(port, "GET", "/docs", headers={"Accept": "text/html"})
        self.assertEqual(status, 303)
        self.assertEqual(hdrs.get("location"), "/docs/login")

        status, _, login_html = self._request(port, "GET", "/docs/login")
        self.assertEqual(status, 200)
        self.assertIn(b'href="/docs/static/style.css"', login_html)
        self.assertIn(b'action="/docs/login"', login_html)
        csrf_token = self._extract_csrf(login_html)

        status, _, css_body = self._request(port, "GET", "/docs/static/style.css")
        self.assertEqual(status, 200)
        self.assertIn(b"nav.sidebar", css_body)

        # Login POST to /docs/login -> 303 /docs/ with __Host- cookie at Path=/
        payload = urlencode(
            {"csrf_token": csrf_token, "username": self.USER, "password": self.PASSWORD}
        ).encode("utf-8")
        status, hdrs, _ = self._request(
            port,
            "POST",
            "/docs/login",
            headers={"Content-Type": "application/x-www-form-urlencoded"},
            body=payload,
        )
        self.assertEqual(status, 303)
        self.assertEqual(hdrs.get("location"), "/docs/")
        set_cookie = hdrs.get("set-cookie", "")
        self.assertTrue(set_cookie.startswith("__Host-bidpulse_docs_session="))
        self.assertIn("Path=/", set_cookie)
        self.assertIn("HttpOnly", set_cookie)
        self.assertIn("Secure", set_cookie)
        self.assertIn("SameSite=Strict", set_cookie)
        cookie_pair = set_cookie.split(";", 1)[0]

        # Authenticated GET /docs/ rewrites nav and logout links under /docs
        status, _, docs_html = self._request(port, "GET", "/docs/", headers={"Cookie": cookie_pair})
        self.assertEqual(status, 200)
        self.assertIn(b'href="/docs/c4/01-system-context.md"', docs_html)
        self.assertIn(b'action="/docs/logout"', docs_html)
        logout_csrf = self._extract_csrf(docs_html)

        # Authenticated GET /docs/c4/01-system-context.md rewrites SVG asset paths under /docs
        status, _, c1_html = self._request(
            port, "GET", "/docs/c4/01-system-context.md", headers={"Cookie": cookie_pair}
        )
        self.assertEqual(status, 200)
        self.assertIn(b'src="/docs/c4/assets/', c1_html)

        # POST /docs/logout -> 303 /docs/login and revokes session
        status, hdrs, _ = self._request(
            port,
            "POST",
            "/docs/logout",
            headers={
                "Cookie": cookie_pair,
                "Content-Type": "application/x-www-form-urlencoded",
            },
            body=urlencode({"csrf_token": logout_csrf}).encode("utf-8"),
        )
        self.assertEqual(status, 303)
        self.assertEqual(hdrs.get("location"), "/docs/login")

        status, hdrs, _ = self._request(
            port, "GET", "/docs/", headers={"Cookie": cookie_pair, "Accept": "text/html"}
        )
        self.assertEqual(status, 303)
        self.assertEqual(hdrs.get("location"), "/docs/login")


if __name__ == "__main__":
    unittest.main()
