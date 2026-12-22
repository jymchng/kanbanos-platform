/**
 * Rate-limit feedback shared by the REST client and the toast layer.
 *
 * A 429 answer carries Retry-After (seconds or an HTTP date). Reads and other
 * idempotent requests may wait and retry; writes that are not idempotent
 * (POST, PATCH) are never retried blindly, because the server may already have
 * applied them.
 */

export const RATE_LIMIT_EVENT = "kanbanos:rate-limit";

/** How many extra attempts an idempotent request gets after a 429. */
export const MAX_RATE_LIMIT_RETRIES = 2;

/** First backoff step; each further attempt doubles it. */
export const RETRY_BASE_MS = 500;

/** Never wait longer than this between attempts. */
export const RETRY_MAX_MS = 30_000;

/** Longer Retry-After values are surfaced to the user instead of awaited. */
export const MAX_AUTO_RETRY_WAIT_MS = 10_000;

export interface RateLimitNotice {
  path: string;
  method: string;
  /** 1-based retry attempt this notice describes. */
  attempt: number;
  retryAfterMs: number;
  /** Whether the client will actually wait and try again. */
  retried: boolean;
}

/** Publishes a rate-limit notice for the toast layer. */
export function notifyRateLimit(detail: RateLimitNotice): void {
  if (typeof window === "undefined") return;
  window.dispatchEvent(new CustomEvent<RateLimitNotice>(RATE_LIMIT_EVENT, { detail }));
}

/**
 * Retry-After is either delta-seconds ("120") or an HTTP date
 * ("Wed, 21 Oct 2015 07:28:00 GMT"). Returns milliseconds to wait, or null when
 * the header is missing or malformed.
 */
export function parseRetryAfter(value: string | null, now = Date.now()): number | null {
  if (value === null) return null;
  const trimmed = value.trim();
  if (trimmed === "") return null;
  if (/^\d+$/.test(trimmed)) return Number(trimmed) * 1000;
  const at = Date.parse(trimmed);
  if (Number.isNaN(at)) return null;
  return Math.max(0, at - now);
}

/**
 * Delay before the next attempt: the server's Retry-After when present,
 * otherwise exponential backoff with equal jitter. `random` is injectable so
 * tests are deterministic.
 */
export function rateLimitDelayMs(
  retryAfter: string | null,
  attempt: number,
  random: () => number = Math.random,
): number {
  const fromHeader = parseRetryAfter(retryAfter);
  if (fromHeader !== null) return Math.min(fromHeader, RETRY_MAX_MS);
  const ceiling = Math.min(RETRY_BASE_MS * 2 ** Math.max(attempt - 1, 0), RETRY_MAX_MS);
  const half = ceiling / 2;
  return Math.round(half + random() * half);
}

const IDEMPOTENT_METHODS = new Set(["GET", "HEAD", "OPTIONS", "PUT", "DELETE"]);

/** Only requests that can safely be repeated are retried. */
export function isIdempotentMethod(method: string): boolean {
  return IDEMPOTENT_METHODS.has(method.toUpperCase());
}
