import { describe, expect, it } from "vitest";
import {
  computeRemainingMs,
  formatAuctionStatus,
  formatCountdown,
  formatMoney,
  formatTimeRemaining,
  maskEmail,
} from "@/lib/contracts";
import { decodePhoenixFrame, encodePhoenixFrame } from "@/lib/phoenix-socket";

describe("contracts helpers and Phoenix wire encoding", () => {
  it("formats integer minor units accurately", () => {
    expect(formatMoney(12345, "USD")).toBe("$123.45");
    expect(formatMoney(0, "USD")).toBe("$0.00");
  });

  it("masks PII email addresses", () => {
    expect(maskEmail("alice@bidpulse.dev")).toBe("a***@bidpulse.dev");
    expect(maskEmail("x@y.z")).toBe("***");
  });

  it("computes remaining milliseconds with server skew offset", () => {
    const now = Date.UTC(2026, 10, 26, 12, 0, 0);
    const endsAt = new Date(now + 25_000).toISOString();
    expect(computeRemainingMs(endsAt, 5_000, now)).toBe(20_000);
    expect(formatCountdown(65_000)).toBe("01:05");
  });

  it("formats auction status badges and time remaining cleanly", () => {
    expect(formatAuctionStatus("NO_BIDS")).toBe("No Bids");
    expect(formatAuctionStatus("ACTIVE")).toBe("Active");
    expect(formatAuctionStatus("SETTLED")).toBe("Settled");
    expect(formatTimeRemaining("NO_BIDS", 0)).toBe("Ended");
    expect(formatTimeRemaining("SETTLED", 0)).toBe("Ended");
    expect(formatTimeRemaining("CANCELLED", 0)).toBe("Ended");
    expect(formatTimeRemaining("ACTIVE", 0)).toBe("Ended");
    expect(formatTimeRemaining("SCHEDULED", 10_000)).toBe("Not started");
    expect(formatTimeRemaining("ACTIVE", 65_000)).toBe("01:05");
  });

  it("encodes and decodes Phoenix v2 JSON wire frames", () => {
    const raw = encodePhoenixFrame([
      "1",
      "2",
      "auction:abc",
      "place_bid",
      { amount_cents: 1500 },
    ]);
    const decoded = decodePhoenixFrame(raw);
    expect(decoded).toEqual([
      "1",
      "2",
      "auction:abc",
      "place_bid",
      { amount_cents: 1500 },
    ]);
    expect(decodePhoenixFrame("{bad-json")).toBeNull();
  });
});
