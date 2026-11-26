import { NextRequest, NextResponse } from "next/server";

export function buildSecurityHeaders(nonce: string): Record<string, string> {
  const wsUrl = process.env.NEXT_PUBLIC_REALTIME_WS_URL ?? "ws://127.0.0.1:4000/socket/websocket";
  let wsOrigin = "ws://127.0.0.1:4000";
  try {
    const parsed = new URL(wsUrl);
    wsOrigin = `${parsed.protocol}//${parsed.host}`;
  } catch {
    wsOrigin = "ws://127.0.0.1:4000";
  }

  const csp = [
    "default-src 'self'",
    `script-src 'self' 'nonce-${nonce}'`,
    "style-src 'self'",
    "img-src 'self' data:",
    `connect-src 'self' ${wsOrigin} ws://localhost:4000 wss:`,
    "object-src 'none'",
    "base-uri 'self'",
    "frame-ancestors 'none'",
  ].join("; ");

  return {
    "Content-Security-Policy": csp,
    "X-Content-Type-Options": "nosniff",
    "X-Frame-Options": "DENY",
    "Referrer-Policy": "no-referrer",
    "Permissions-Policy": "camera=(), microphone=(), geolocation=()",
  };
}

export function middleware(request: NextRequest): NextResponse {
  const nonce = Buffer.from(crypto.randomUUID()).toString("base64");
  const requestHeaders = new Headers(request.headers);
  requestHeaders.set("x-nonce", nonce);

  const response = NextResponse.next({
    request: { headers: requestHeaders },
  });

  const headers = buildSecurityHeaders(nonce);
  for (const [key, value] of Object.entries(headers)) {
    response.headers.set(key, value);
  }
  return response;
}

export const config = {
  matcher: ["/((?!_next/static|_next/image|favicon.ico).*)"],
};
