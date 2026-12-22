import { describe, expect, it } from "vitest";
import { priorityDotClass, priorityShapeClass } from "../CalendarChip";

describe("calendar priority cues", () => {
  it("gives every priority a distinct shape in addition to colour", () => {
    const shapes = ["critical", "high", "medium", "low"].map(priorityShapeClass);
    expect(new Set(shapes).size).toBe(4);
  });

  it("keeps the grayscale-indistinguishable medium/low pair apart by shape", () => {
    // sky-500 and slate-500 have almost the same grayscale luminance.
    expect(priorityDotClass("medium")).not.toBe(priorityDotClass("low"));
    expect(priorityShapeClass("medium")).not.toBe(priorityShapeClass("low"));
  });
});
