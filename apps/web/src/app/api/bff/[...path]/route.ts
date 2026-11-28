import { NextRequest, NextResponse } from "next/server";
import {
  getCoreApiBaseUrl,
  isMethodAllowed,
  validateBffSegments,
  validateSameOriginMutation,
} from "@/lib/bff";

const FORWARDED_REQ_HEADERS = [
  "cookie",
  "content-type",
  "x-csrf-token",
  "idempotency-key",
  "x-request-id",
  "x-trace-id",
];

async function proxyRequest(
  request: NextRequest,
  context: { params: Promise<{ path: string[] }> }
): Promise<NextResponse> {
  if (!isMethodAllowed(request.method)) {
    return NextResponse.json(
      { code: "METHOD_NOT_ALLOWED", message: "method not allowed" },
      { status: 405, headers: { "Cache-Control": "no-store" } }
    );
  }

  const { path: segments } = await context.params;
  const validated = validateBffSegments(segments);
  if (!validated.ok) {
    return NextResponse.json(
      { code: "INVALID_PATH", message: validated.message },
      { status: validated.status, headers: { "Cache-Control": "no-store" } }
    );
  }

  const targetUrl = `${getCoreApiBaseUrl()}${validated.path}${request.nextUrl.search}`;
  const headers = new Headers();
  for (const name of FORWARDED_REQ_HEADERS) {
    const val = request.headers.get(name);
    if (val) {
      headers.set(name, val);
    }
  }

  const hasBody = request.method !== "GET" && request.method !== "HEAD";
  const body = hasBody ? await request.arrayBuffer() : undefined;
  const hasNonEmptyBody = Boolean(body && body.byteLength > 0);

  const originGuard = validateSameOriginMutation({
    method: request.method,
    headers: request.headers,
    expectedOrigin: request.nextUrl.origin,
    hasBody: hasNonEmptyBody,
  });
  if (!originGuard.ok) {
    return NextResponse.json(
      {
        code: originGuard.status === 415 ? "UNSUPPORTED_MEDIA_TYPE" : "FORBIDDEN",
        message: originGuard.message,
      },
      { status: originGuard.status, headers: { "Cache-Control": "no-store" } }
    );
  }

  let upstream: Response;
  try {
    upstream = await fetch(targetUrl, {
      method: request.method,
      headers,
      body: body && body.byteLength > 0 ? body : undefined,
      cache: "no-store",
      redirect: "manual",
    });
  } catch {
    return NextResponse.json(
      { code: "UPSTREAM_UNAVAILABLE", message: "core API unavailable" },
      { status: 502, headers: { "Cache-Control": "no-store" } }
    );
  }

  const respHeaders = new Headers();
  respHeaders.set("Cache-Control", "no-store");
  const contentType = upstream.headers.get("content-type");
  if (contentType) {
    respHeaders.set("Content-Type", contentType);
  }

  const setCookies =
    typeof upstream.headers.getSetCookie === "function"
      ? upstream.headers.getSetCookie()
      : [];
  for (const cookie of setCookies) {
    respHeaders.append("Set-Cookie", cookie);
  }

  const respBody = upstream.status === 204 ? null : await upstream.arrayBuffer();
  return new NextResponse(respBody, {
    status: upstream.status,
    headers: respHeaders,
  });
}

export async function GET(
  request: NextRequest,
  context: { params: Promise<{ path: string[] }> }
): Promise<NextResponse> {
  return proxyRequest(request, context);
}

export async function POST(
  request: NextRequest,
  context: { params: Promise<{ path: string[] }> }
): Promise<NextResponse> {
  return proxyRequest(request, context);
}

export async function PATCH(
  request: NextRequest,
  context: { params: Promise<{ path: string[] }> }
): Promise<NextResponse> {
  return proxyRequest(request, context);
}
