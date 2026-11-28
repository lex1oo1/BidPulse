import { describe, expect, it } from "vitest";
import {
  buildSafeCoreUrl,
  isMethodAllowed,
  validateBffSegments,
  validateSameOriginMutation,
} from "@/lib/bff";
import { buildSecurityHeaders } from "@/middleware";

describe("BFF security allow-list and CSP headers", () => {
  it("accepts allow-listed prefixes and blocks traversal or unknown routes", () => {
    expect(validateBffSegments(["auctions", "123", "bids"])).toEqual({
      ok: true,
      path: "/api/v1/auctions/123/bids",
    });
    expect(validateBffSegments(["..", "admin"])).toMatchObject({ ok: false, status: 400 });
    expect(validateBffSegments(["auth%2f.."])).toMatchObject({ ok: false, status: 400 });
    expect(validateBffSegments(["auctions", "bad?query=1"])).toMatchObject({ ok: false, status: 400 });
    expect(validateBffSegments(["internal", "secret"])).toMatchObject({
      ok: false,
      status: 403,
    });
    expect(buildSafeCoreUrl("/api/v1/auctions", "?status=ACTIVE")).toContain("/api/v1/auctions?status=ACTIVE");
    expect(buildSafeCoreUrl("//evil.example/steal", "")).toBeNull();
  });

  it("enforces strict HTTP method allow-list", () => {
    expect(isMethodAllowed("GET")).toBe(true);
    expect(isMethodAllowed("POST")).toBe(true);
    expect(isMethodAllowed("PATCH")).toBe(true);
    expect(isMethodAllowed("DELETE")).toBe(false);
    expect(isMethodAllowed("TRACE")).toBe(false);
  });

  it("produces strict CSP without unsafe-inline, unsafe-eval, or wildcard wss", () => {
    const devHeaders = buildSecurityHeaders("nonce123", false);
    expect(devHeaders["Content-Security-Policy"]).toContain("'nonce-nonce123'");
    expect(devHeaders["Content-Security-Policy"]).toContain("form-action 'self'");
    expect(devHeaders["Content-Security-Policy"]).not.toContain("unsafe-inline");
    expect(devHeaders["Content-Security-Policy"]).not.toContain("unsafe-eval");
    expect(devHeaders["Content-Security-Policy"]).not.toMatch(/wss:(?!\/\/)/);
    expect(devHeaders["X-Frame-Options"]).toBe("DENY");
    expect(devHeaders["X-Content-Type-Options"]).toBe("nosniff");

    const prodHeaders = buildSecurityHeaders("nonceProd", true);
    expect(prodHeaders["Content-Security-Policy"]).not.toContain("ws://localhost:4000");
    expect(prodHeaders["Strict-Transport-Security"]).toBe("max-age=63072000; includeSubDomains");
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
