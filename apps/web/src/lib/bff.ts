const ALLOWED_PREFIXES = new Set([
  "auth",
  "auctions",
  "wallet",
  "notifications",
  "admin",
]);

const ALLOWED_METHODS = new Set(["GET", "POST", "PATCH"]);
const STATE_CHANGING_METHODS = new Set(["POST", "PATCH", "PUT", "DELETE"]);
const SAFE_SEGMENT_RE = /^[A-Za-z0-9_-]{1,128}$/;

export function validateBffSegments(segments: string[]): { ok: true; path: string } | { ok: false; status: number; message: string } {
  if (!Array.isArray(segments) || segments.length === 0) {
    return { ok: false, status: 400, message: "empty API path" };
  }

  for (const seg of segments) {
    if (!seg || !SAFE_SEGMENT_RE.test(seg)) {
      return { ok: false, status: 400, message: "invalid path segment" };
    }
  }

  if (!ALLOWED_PREFIXES.has(segments[0])) {
    return { ok: false, status: 403, message: "route not allow-listed" };
  }

  return { ok: true, path: `/api/v1/${segments.map(encodeURIComponent).join("/")}` };
}

export function buildSafeCoreUrl(path: string, search: string): string | null {
  try {
    const base = new URL(getCoreApiBaseUrl());
    const target = new URL(`${path}${search}`, base);
    if (target.origin !== base.origin || !target.pathname.startsWith("/api/v1/")) {
      return null;
    }
    return target.toString();
  } catch {
    return null;
  }
}

export function validateSameOriginMutation(params: {
  method: string;
  headers: Headers;
  expectedOrigin: string;
  hasBody: boolean;
}): { ok: true } | { ok: false; status: number; message: string } {
  if (!STATE_CHANGING_METHODS.has(params.method.toUpperCase())) {
    return { ok: true };
  }

  const secFetchSite = params.headers.get("sec-fetch-site")?.trim().toLowerCase();
  if (secFetchSite && secFetchSite !== "same-origin" && secFetchSite !== "none") {
    return { ok: false, status: 403, message: "cross-site request blocked" };
  }

  const allowedOrigins = new Set<string>();
  if (params.expectedOrigin) {
    allowedOrigins.add(params.expectedOrigin.trim());
  }
  const extraOrigins = process.env.ALLOWED_ORIGINS ?? "";
  for (const item of extraOrigins.split(",")) {
    const trimmed = item.trim();
    if (trimmed) {
      allowedOrigins.add(trimmed);
    }
  }

  const origin = params.headers.get("origin")?.trim();
  if (origin) {
    if (!allowedOrigins.has(origin)) {
      return { ok: false, status: 403, message: "origin not allowed" };
    }
  } else if (secFetchSite !== "same-origin") {
    return { ok: false, status: 403, message: "origin verification required" };
  }

  if (params.hasBody) {
    const contentType = params.headers.get("content-type")?.trim().toLowerCase() ?? "";
    if (!contentType.startsWith("application/json")) {
      return { ok: false, status: 415, message: "content-type must be application/json" };
    }
  }

  return { ok: true };
}

export function isMethodAllowed(method: string): boolean {
  return ALLOWED_METHODS.has(method.toUpperCase());
}

export function getCoreApiBaseUrl(): string {
  return (process.env.CORE_API_URL ?? "http://127.0.0.1:8080").replace(/\/+$/, "");
}
