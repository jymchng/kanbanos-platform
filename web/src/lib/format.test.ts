import { describe, expect, it, vi } from "vitest";
import { formatDate, formatDateTime, formatRelative } from "./format";

describe("date formatters", () => {
  it.each([
    "2026-01-02T03:04:05Z",
    "2026-12-31T23:59:59Z",
    "2024-02-29T12:00:00Z",
  ])("keeps the native default output for %s", (iso) => {
    expect(formatDate(iso)).toBe(new Date(iso).toLocaleDateString());
    expect(formatDateTime(iso)).toBe(new Date(iso).toLocaleString());
  });

  it("returns empty for missing or invalid input", () => {
    expect(formatDate(undefined)).toBe("");
    expect(formatDateTime(null)).toBe("");
    expect(formatDate("not-a-date")).toBe("");
    expect(formatDateTime("not-a-date")).toBe("");
  });
});

describe("formatRelative", () => {
  it("describes future times instead of clamping to just now", () => {
    vi.useFakeTimers();
    vi.setSystemTime(new Date("2026-12-22T12:00:00Z"));
    try {
      expect(formatRelative("2026-12-22T12:00:30Z")).toBe("in a moment");
      expect(formatRelative("2026-12-22T12:30:00Z")).toBe("in 30m");
      expect(formatRelative("2026-12-22T15:00:00Z")).toBe("in 3h");
      expect(formatRelative("2026-12-25T12:00:00Z")).toBe("in 3d");
    } finally {
      vi.useRealTimers();
    }
  });
});
