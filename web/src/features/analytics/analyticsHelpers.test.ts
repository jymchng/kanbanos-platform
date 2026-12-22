import { describe, expect, it } from "vitest";
import { defaultRange, formatDuration } from "./analyticsHelpers";

describe("formatDuration", () => {
  it("scales from seconds to days", () => {
    expect(formatDuration(45)).toBe("45s");
    expect(formatDuration(90)).toBe("1m");
    expect(formatDuration(3 * 3600 + 5 * 60)).toBe("3h 5m");
    expect(formatDuration(2 * 86400 + 3 * 3600)).toBe("2d 3h");
  });

  it("shows a dash for missing values and clamps negatives", () => {
    expect(formatDuration(undefined)).toBe("–");
    expect(formatDuration(-10)).toBe("0s");
  });
});

describe("defaultRange", () => {
  it("returns an inclusive 30-day UTC window", () => {
    const range = defaultRange(new Date("2026-03-31T23:30:00Z"));
    expect(range).toEqual({ from: "2026-03-02", to: "2026-03-31" });
  });
});
