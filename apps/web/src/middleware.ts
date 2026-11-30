import { NextRequest, NextResponse } from "next/server";

export function buildSecurityHeaders(
  nonce: string,
  isProd = process.env.NODE_ENV === "production"
): Record<string, string> {
  const wsUrl = process.env.NEXT_PUBLIC_REALTIME_WS_URL ?? "ws://127.0.0.1:4000/socket/websocket";
  let wsOrigin = "";
  try {
    const parsed = new URL(wsUrl);
    if (isProd ? parsed.protocol === "wss:" : parsed.protocol === "ws:" || parsed.protocol === "wss:") {
      wsOrigin = `${parsed.protocol}//${parsed.host}`;
    }
  } catch {
    wsOrigin = "";
  }

  const connectSources = ["'self'"];
  if (wsOrigin) {
    connectSources.push(wsOrigin);
  }
  if (!isProd && wsOrigin !== "ws://localhost:4000") {
    connectSources.push("ws://localhost:4000");
  }

  const csp = [
    "default-src 'self'",
    `script-src 'self' 'nonce-${nonce}'`,
    "style-src 'self'",
    "img-src 'self' data:",
    `connect-src ${connectSources.join(" ")}`,
    "form-action 'self'",
    "object-src 'none'",
    "base-uri 'self'",
    "frame-ancestors 'none'",
  ].join("; ");

  const headers: Record<string, string> = {
    "Content-Security-Policy": csp,
    "X-Content-Type-Options": "nosniff",
    "X-Frame-Options": "DENY",
    "Referrer-Policy": "no-referrer",
    "Permissions-Policy": "camera=(), microphone=(), geolocation=()",
  };
  if (isProd) {
    headers["Strict-Transport-Security"] = "max-age=63072000; includeSubDomains";
  }
  return headers;
}

export function middleware(request: NextRequest): NextResponse {
  const nonceBytes = new Uint8Array(16);
  crypto.getRandomValues(nonceBytes);
  const nonce = Buffer.from(nonceBytes).toString("base64");
  const headers = buildSecurityHeaders(nonce);

  const requestHeaders = new Headers(request.headers);
  requestHeaders.delete("content-security-policy-report-only");
  requestHeaders.set("x-nonce", nonce);
  requestHeaders.set("Content-Security-Policy", headers["Content-Security-Policy"]);

  const response = NextResponse.next({
    request: { headers: requestHeaders },
  });

  for (const [key, value] of Object.entries(headers)) {
    response.headers.set(key, value);
  }
  return response;
}

export const config = {
  matcher: ["/((?!_next/static|_next/image|favicon.ico).*)"],
};
