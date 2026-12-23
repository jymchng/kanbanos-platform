import { describe, expect, it } from "vitest";
import { staleBaselineEntries, violationKey, type A11yViolation } from "./rules";

const violation = (target: string): A11yViolation => ({
  scenario: "route:/x",
  rule: "missing-label",
  target,
  detail: "no label",
});

describe("staleBaselineEntries", () => {
  it("returns entries that no longer occur", () => {
    const current = [violation("input#a")];
    const baseline = [violationKey(violation("input#a")), violationKey(violation("input#b"))];
    expect(staleBaselineEntries(current, baseline)).toEqual([violationKey(violation("input#b"))]);
  });

  it("is empty when every entry still occurs", () => {
    const current = [violation("input#a")];
    expect(staleBaselineEntries(current, [violationKey(violation("input#a"))])).toEqual([]);
  });
});
