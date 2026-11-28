import { NextRequest, NextResponse } from "next/server";
import {
  buildSafeCoreUrl,
  isMethodAllowed,
  validateBffSegments,
  validateSameOriginMutation,
} from "@/lib/bff";

const MAX_REQUEST_BODY_BYTES = 1 * 1024 * 1024;
const MAX_RESPONSE_BODY_BYTES = 5 * 1024 * 1024;
const UPSTREAM_TIMEOUT_MS = 15_000;

async function readBodyWithLimit(resp: Response, maxBytes: number): Promise<Uint8Array | null> {
  if (!resp.body) {
    const buf = new Uint8Array(await resp.arrayBuffer());
    return buf.byteLength > maxBytes ? null : buf;
  }
  const reader = resp.body.getReader();
  const chunks: Uint8Array[] = [];
  let total = 0;
  try {
    for (;;) {
      const { done, value } = await reader.read();
      if (done) {
        break;
      }
      if (!value) {
        continue;
      }
      total += value.byteLength;
      if (total > maxBytes) {
        await reader.cancel();
        return null;
      }
      chunks.push(value);
    }
  } finally {
    reader.releaseLock();
  }
  const combined = new Uint8Array(total);
  let offset = 0;
  for (const chunk of chunks) {
    combined.set(chunk, offset);
    offset += chunk.byteLength;
  }
  return combined;
}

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

  const targetUrl = buildSafeCoreUrl(validated.path, request.nextUrl.search);
  if (!targetUrl) {
    return NextResponse.json(
      { code: "INVALID_PATH", message: "invalid upstream target" },
      { status: 400, headers: { "Cache-Control": "no-store" } }
    );
  }

  const headers = new Headers();
  for (const name of FORWARDED_REQ_HEADERS) {
    const val = request.headers.get(name);
    if (val) {
      headers.set(name, val);
    }
  }

  const hasBody = request.method !== "GET" && request.method !== "HEAD";
  const contentLength = Number(request.headers.get("content-length") ?? "0");
  if (hasBody && Number.isFinite(contentLength) && contentLength > MAX_REQUEST_BODY_BYTES) {
    return NextResponse.json(
      { code: "PAYLOAD_TOO_LARGE", message: "request body too large" },
      { status: 413, headers: { "Cache-Control": "no-store" } }
    );
  }
  const body = hasBody ? await request.arrayBuffer() : undefined;
  if (body && body.byteLength > MAX_REQUEST_BODY_BYTES) {
    return NextResponse.json(
      { code: "PAYLOAD_TOO_LARGE", message: "request body too large" },
      { status: 413, headers: { "Cache-Control": "no-store" } }
    );
  }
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
      signal: AbortSignal.timeout(UPSTREAM_TIMEOUT_MS),
    });
  } catch (err) {
    const isTimeout =
      err instanceof Error && (err.name === "TimeoutError" || err.name === "AbortError");
    return NextResponse.json(
      {
        code: isTimeout ? "UPSTREAM_TIMEOUT" : "UPSTREAM_UNAVAILABLE",
        message: isTimeout ? "core API request timed out" : "core API unavailable",
      },
      { status: isTimeout ? 504 : 502, headers: { "Cache-Control": "no-store" } }
    );
  }

  const respHeaders = new Headers();
  respHeaders.set("Cache-Control", "no-store");
  const contentType = upstream.headers.get("content-type");
  const normalizedCT = contentType?.toLowerCase() ?? "";
  if (
    upstream.status !== 204 &&
    !normalizedCT.includes("application/json") &&
    !normalizedCT.includes("application/problem+json")
  ) {
    await upstream.body?.cancel();
    return NextResponse.json(
      { code: "INVALID_UPSTREAM_RESPONSE", message: "invalid upstream response type" },
      { status: 502, headers: { "Cache-Control": "no-store" } }
    );
  }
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

  let respBody: BodyInit | null = null;
  if (upstream.status !== 204) {
    const limited = await readBodyWithLimit(upstream, MAX_RESPONSE_BODY_BYTES);
    if (!limited) {
      return NextResponse.json(
        { code: "UPSTREAM_RESPONSE_TOO_LARGE", message: "upstream response exceeded size limit" },
        { status: 502, headers: { "Cache-Control": "no-store" } }
      );
    }
    respBody = limited.buffer.slice(limited.byteOffset, limited.byteOffset + limited.byteLength) as ArrayBuffer;
  }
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
