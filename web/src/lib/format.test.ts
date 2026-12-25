import { afterEach, describe, expect, it, vi } from "vitest";
import {
  formatDate,
  formatDateRange,
  formatDateTime,
  formatDay,
  formatNumber,
  formatPercent,
  formatRelative,
  formatTime,
  formatUnit,
} from "./format";
import { setLocale } from "./locale";

afterEach(() => {
  setLocale(null);
  vi.restoreAllMocks();
});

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

describe("tenant locale", () => {
  const instant = new Date(2026, 11, 25, 15, 4, 5);
  // ICU versions differ in which space they use (U+0020, U+00A0, U+202F).
  const plain = (text: string) => text.replace(/\s/g, " ");

  it("formats dates, times and numbers in en-US", () => {
    setLocale("en-US");
    expect(formatDate(instant)).toBe("12/25/2026");
    expect(plain(formatTime(instant))).toBe("3:04:05 PM");
    expect(plain(formatDateTime(instant))).toBe("12/25/2026, 3:04:05 PM");
    expect(formatNumber(1234567.5)).toBe("1,234,567.5");
    expect(formatPercent(45)).toBe("45%");
    expect(formatUnit(5, "hour")).toBe("5h");
  });

  it("formats dates, times and numbers in de-DE", () => {
    setLocale("de-DE");
    expect(formatDate(instant)).toBe("25.12.2026");
    expect(formatTime(instant)).toBe("15:04:05");
    expect(formatDateTime(instant)).toBe("25.12.2026, 15:04:05");
    expect(formatNumber(1234567.5)).toBe("1.234.567,5");
    expect(plain(formatPercent(45))).toBe("45 %");
  });

  it("formats relative times in the locale's own words", () => {
    vi.spyOn(Date, "now").mockReturnValue(Date.parse("2026-12-22T12:00:00Z"));
    setLocale("en-US");
    expect(formatRelative("2026-12-22T11:59:50Z")).toBe("just now");
    expect(formatRelative("2026-12-22T09:00:00Z")).toBe("3h ago");
    setLocale("fr-FR");
    expect(formatRelative("2026-12-22T11:59:50Z")).toBe("maintenant");
    expect(plain(formatRelative("2026-12-20T12:00:00Z"))).toMatch(/2 j/);
  });

  it.each(["en_US", "not a locale", "xx", "", undefined, 42])("falls back to the browser locale for %j", (bad) => {
    setLocale("de-DE");
    setLocale(bad);
    expect(formatDate(instant)).toBe(instant.toLocaleDateString());
    expect(formatNumber(1234.5)).toBe((1234.5).toLocaleString());
  });

  it("reuses formatters per locale", () => {
    const NumberFormat = Intl.NumberFormat;
    const construct = vi.spyOn(Intl, "NumberFormat").mockImplementation((...args) => new NumberFormat(...args));
    setLocale("sv-SE");
    formatNumber(1);
    formatNumber(2);
    setLocale("fi-FI");
    formatNumber(3);
    setLocale("sv-SE");
    formatNumber(4);
    expect(construct).toHaveBeenCalledTimes(2);
  });

  it("keeps calendar days on their day and collapses ranges", () => {
    setLocale("en-US");
    expect(formatDay("2026-12-25")).toBe("12/25/2026");
    expect(formatDay("week 52")).toBe("week 52");
    const range = formatDateRange(new Date(2026, 11, 21), new Date(2026, 11, 27), {
      month: "short",
      day: "numeric",
      year: "numeric",
    });
    expect(plain(range)).toBe("Dec 21 – 27, 2026");
  });

  it("uses the fallback for a missing number", () => {
    expect(formatNumber(null, "none")).toBe("none");
    expect(formatNumber(undefined)).toBe("");
    expect(formatNumber(0, "none")).toBe("0");
  });
});
