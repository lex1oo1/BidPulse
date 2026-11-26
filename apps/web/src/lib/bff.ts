const ALLOWED_PREFIXES = new Set([
  "auth",
  "auctions",
  "wallet",
  "notifications",
  "admin",
]);

const ALLOWED_METHODS = new Set(["GET", "POST", "PATCH"]);

export function validateBffSegments(segments: string[]): { ok: true; path: string } | { ok: false; status: number; message: string } {
  if (!Array.isArray(segments) || segments.length === 0) {
    return { ok: false, status: 400, message: "empty API path" };
  }

  for (const seg of segments) {
    if (!seg || seg === "." || seg === ".." || seg.includes("/") || seg.includes("\\") || /%2e|%2f|%5c/i.test(seg)) {
      return { ok: false, status: 400, message: "invalid path segment" };
    }
  }

  if (!ALLOWED_PREFIXES.has(segments[0])) {
    return { ok: false, status: 403, message: "route not allow-listed" };
  }

  return { ok: true, path: `/api/v1/${segments.join("/")}` };
}

export function isMethodAllowed(method: string): boolean {
  return ALLOWED_METHODS.has(method.toUpperCase());
}

export function getCoreApiBaseUrl(): string {
  return (process.env.CORE_API_URL ?? "http://127.0.0.1:8080").replace(/\/+$/, "");
}
