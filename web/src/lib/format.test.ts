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

  // Offsets from now, in seconds: past and future seconds, minutes, hours, days.
  const offsets = [-10, 10, -300, 300, -10800, 10800, -259200, 259200];
  const relatives = (locale: string) => {
    vi.spyOn(Date, "now").mockReturnValue(Date.parse("2026-12-22T12:00:00Z"));
    setLocale(locale);
    return offsets.map((offset) => plain(formatRelative(new Date(Date.now() + offset * 1000).toISOString())));
  };

  it.each([
    ["en", ["just now", "in a moment", "5m ago", "in 5m", "3h ago", "in 3h", "3d ago", "in 3d"]],
    ["en-GB", ["just now", "in a moment", "5m ago", "in 5m", "3h ago", "in 3h", "3d ago", "in 3d"]],
    [
      "fr-FR",
      ["maintenant", "dans 10 s", "il y a 5 min", "dans 5 min", "il y a 3 h", "dans 3 h", "il y a 3 j", "dans 3 j"],
    ],
    [
      "de-DE",
      ["jetzt", "in 10 Sek.", "vor 5 Min.", "in 5 Min.", "vor 3 Std.", "in 3 Std.", "vor 3 Tagen", "in 3 Tagen"],
    ],
    ["ja-JP", ["今", "10 秒後", "5 分前", "5 分後", "3 時間前", "3 時間後", "3 日前", "3 日後"]],
  ])("writes relative times in %s", (locale, expected) => {
    expect(relatives(locale)).toEqual(expected);
  });

  it("shows the date when a locale only has signed relative numbers", () => {
    // Intl's own answer in Kinyarwanda is "-3 min": it has no wording for it.
    for (const text of relatives("rw").slice(2)) {
      expect(text).toContain("2026");
      expect(text).not.toMatch(/^[+\-\u2212]/);
    }
  });

  it.each(["en_US", "not a locale", "xx", "", undefined, 42])("falls back to the browser locale for %j", (bad) => {
    setLocale("de-DE");
    setLocale(bad);
    expect(formatDate(instant)).toBe(instant.toLocaleDateString());
    expect(formatNumber(1234.5)).toBe((1234.5).toLocaleString());
  });

  it("reuses formatters per locale", () => {
    const NumberFormat = Intl.NumberFormat;
    const construct = vi.spyOn(Intl, "NumberFormat").mockImplementation(function (...args) {
      return new NumberFormat(...args);
    });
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
