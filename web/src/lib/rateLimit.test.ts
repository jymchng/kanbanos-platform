import { describe, expect, it } from "vitest";
import {
  MAX_AUTO_RETRY_WAIT_MS,
  RETRY_MAX_MS,
  isIdempotentMethod,
  parseRetryAfter,
  rateLimitDelayMs,
} from "./rateLimit";

describe("parseRetryAfter", () => {
  it("reads delta-seconds", () => {
    expect(parseRetryAfter("2")).toBe(2000);
    expect(parseRetryAfter(" 0 ")).toBe(0);
  });

  it("reads an HTTP date relative to now", () => {
    const now = Date.parse("2026-12-22T12:00:00Z");
    expect(parseRetryAfter("Tue, 22 Dec 2026 12:00:05 GMT", now)).toBe(5000);
  });

  it("clamps a date in the past to zero", () => {
    const now = Date.parse("2026-12-22T12:00:00Z");
    expect(parseRetryAfter("Tue, 22 Dec 2026 11:59:00 GMT", now)).toBe(0);
  });

  it("returns null for a missing or malformed header", () => {
    expect(parseRetryAfter(null)).toBeNull();
    expect(parseRetryAfter("")).toBeNull();
    expect(parseRetryAfter("soon")).toBeNull();
  });
});

describe("rateLimitDelayMs", () => {
  it("honours Retry-After", () => {
    expect(rateLimitDelayMs("3", 1, () => 0)).toBe(3000);
  });

  it("caps Retry-After at the maximum wait", () => {
    expect(rateLimitDelayMs("3600", 1, () => 0)).toBe(RETRY_MAX_MS);
  });

  it("backs off exponentially with jitter when the header is absent", () => {
    expect(rateLimitDelayMs(null, 1, () => 0)).toBe(250);
    expect(rateLimitDelayMs(null, 1, () => 1)).toBe(500);
    expect(rateLimitDelayMs(null, 2, () => 0)).toBe(500);
    expect(rateLimitDelayMs(null, 2, () => 1)).toBe(1000);
  });

  it("caps the exponential backoff", () => {
    expect(rateLimitDelayMs(null, 20, () => 1)).toBe(RETRY_MAX_MS);
  });

  it("keeps short waits eligible for automatic retry", () => {
    expect(rateLimitDelayMs("5", 1, () => 0)).toBeLessThanOrEqual(MAX_AUTO_RETRY_WAIT_MS);
  });
});

describe("isIdempotentMethod", () => {
  it.each(["GET", "HEAD", "OPTIONS", "PUT", "DELETE", "get"])("accepts %s", (method) => {
    expect(isIdempotentMethod(method)).toBe(true);
  });

  it.each(["POST", "PATCH", "post"])("refuses %s", (method) => {
    expect(isIdempotentMethod(method)).toBe(false);
  });
});
