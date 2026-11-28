import { describe, expect, it } from "vitest";
import { isMethodAllowed, validateBffSegments, validateSameOriginMutation } from "@/lib/bff";
import { buildSecurityHeaders } from "@/middleware";

describe("BFF security allow-list and CSP headers", () => {
  it("accepts allow-listed prefixes and blocks traversal or unknown routes", () => {
    expect(validateBffSegments(["auctions", "123", "bids"])).toEqual({
      ok: true,
      path: "/api/v1/auctions/123/bids",
    });
    expect(validateBffSegments(["..", "admin"])).toMatchObject({ ok: false, status: 400 });
    expect(validateBffSegments(["auth%2f.."])).toMatchObject({ ok: false, status: 400 });
    expect(validateBffSegments(["internal", "secret"])).toMatchObject({
      ok: false,
      status: 403,
    });
  });

  it("enforces strict HTTP method allow-list", () => {
    expect(isMethodAllowed("GET")).toBe(true);
    expect(isMethodAllowed("POST")).toBe(true);
    expect(isMethodAllowed("PATCH")).toBe(true);
    expect(isMethodAllowed("DELETE")).toBe(false);
    expect(isMethodAllowed("TRACE")).toBe(false);
  });

  it("produces strict CSP without unsafe-inline or unsafe-eval", () => {
    const headers = buildSecurityHeaders("nonce123");
    expect(headers["Content-Security-Policy"]).toContain("'nonce-nonce123'");
    expect(headers["Content-Security-Policy"]).not.toContain("unsafe-inline");
    expect(headers["Content-Security-Policy"]).not.toContain("unsafe-eval");
    expect(headers["X-Frame-Options"]).toBe("DENY");
    expect(headers["X-Content-Type-Options"]).toBe("nosniff");
  });

  it("blocks cross-site and non-JSON simple-request CSRF on BFF mutations", () => {
    const crossOriginHeaders = new Headers({
      origin: "https://evil.example",
      "content-type": "application/json",
      "sec-fetch-site": "cross-site",
    });
    expect(
      validateSameOriginMutation({
        method: "POST",
        headers: crossOriginHeaders,
        expectedOrigin: "http://127.0.0.1:3000",
        hasBody: true,
      })
    ).toMatchObject({ ok: false, status: 403 });

    const textPlainLoginCsrf = new Headers({
      origin: "http://127.0.0.1:3000",
      "content-type": "text/plain",
      "sec-fetch-site": "same-origin",
    });
    expect(
      validateSameOriginMutation({
        method: "POST",
        headers: textPlainLoginCsrf,
        expectedOrigin: "http://127.0.0.1:3000",
        hasBody: true,
      })
    ).toMatchObject({ ok: false, status: 415 });

    const validJsonPost = new Headers({
      origin: "http://127.0.0.1:3000",
      "content-type": "application/json",
      "sec-fetch-site": "same-origin",
    });
    expect(
      validateSameOriginMutation({
        method: "POST",
        headers: validJsonPost,
        expectedOrigin: "http://127.0.0.1:3000",
        hasBody: true,
      })
    ).toEqual({ ok: true });

    const bodylessPost = new Headers({
      origin: "http://127.0.0.1:3000",
      "sec-fetch-site": "same-origin",
    });
    expect(
      validateSameOriginMutation({
        method: "POST",
        headers: bodylessPost,
        expectedOrigin: "http://127.0.0.1:3000",
        hasBody: false,
      })
    ).toEqual({ ok: true });
  });
});
