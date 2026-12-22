import { describe, expect, it } from "vitest";
import { agingBucket, agingInfo, DEFAULT_AGING_THRESHOLDS, formatAge, formatAgeLong } from "../aging";

const base = Date.UTC(2026, 0, 10, 12, 0, 0);
const hoursAgo = (hours: number) => new Date(base - hours * 3_600_000).toISOString();

describe("aging buckets", () => {
  it("classifies by the configured thresholds", () => {
    expect(agingBucket(hoursAgo(1), base)).toBe("fresh");
    expect(agingBucket(hoursAgo(23), base)).toBe("fresh");
    expect(agingBucket(hoursAgo(24), base)).toBe("warn");
    expect(agingBucket(hoursAgo(71), base)).toBe("warn");
    expect(agingBucket(hoursAgo(72), base)).toBe("stale");
    expect(agingBucket(hoursAgo(167), base)).toBe("stale");
    expect(agingBucket(hoursAgo(168), base)).toBe("critical");
    expect(agingBucket(hoursAgo(500), base)).toBe("critical");
  });

  it("honors custom thresholds", () => {
    const tight = { warnHours: 2, staleHours: 4, criticalHours: 8 };
    expect(agingBucket(hoursAgo(1), base, tight)).toBe("fresh");
    expect(agingBucket(hoursAgo(2), base, tight)).toBe("warn");
    expect(agingBucket(hoursAgo(4), base, tight)).toBe("stale");
    expect(agingBucket(hoursAgo(8), base, tight)).toBe("critical");
  });

  it("returns null without a usable entry time", () => {
    expect(agingBucket(undefined, base)).toBeNull();
    expect(agingBucket(null, base)).toBeNull();
    expect(agingBucket("not-a-date", base)).toBeNull();
  });

  it("clamps a clock skew in the future to zero", () => {
    expect(agingBucket(new Date(base + 60_000).toISOString(), base)).toBe("fresh");
  });

  it("formats the badge and tooltip", () => {
    expect(formatAge(45 * 60_000)).toBe("45m");
    expect(formatAge(5 * 3_600_000)).toBe("5h");
    expect(formatAge(50 * 3_600_000)).toBe("2d");
    expect(formatAgeLong(51 * 3_600_000)).toBe("2d 3h");
    const info = agingInfo(hoursAgo(50), base, "ready", DEFAULT_AGING_THRESHOLDS);
    expect(info?.bucket).toBe("warn");
    expect(info?.label).toBe("2d");
    expect(info?.tooltip).toMatch(/In ready for 2d 2h/);
  });
});
