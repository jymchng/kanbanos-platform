import { describe, expect, it } from "vitest";
import { windowForOffsets } from "./VirtualList";

describe("windowForOffsets", () => {
  const offsets = [0, 100, 200, 300, 400];

  it("returns an empty window when there are no rows", () => {
    expect(windowForOffsets([], 0, 400, 4)).toEqual({ start: 0, end: 0 });
  });

  it("renders only the rows intersecting the viewport", () => {
    expect(windowForOffsets(offsets, 150, 100, 0)).toEqual({ start: 1, end: 3 });
  });

  it("adds the overscan on both sides", () => {
    expect(windowForOffsets(offsets, 150, 100, 2)).toEqual({ start: 0, end: 5 });
  });

  it("clamps at the end of the list", () => {
    expect(windowForOffsets(offsets, 10_000, 400, 3)).toEqual({ start: 1, end: 5 });
  });

  it("covers the first viewport from the top", () => {
    expect(windowForOffsets(offsets, 0, 250, 0)).toEqual({ start: 0, end: 3 });
  });

  it("handles a zero-height viewport without rendering anything", () => {
    expect(windowForOffsets(offsets, 0, 0, 0)).toEqual({ start: 0, end: 0 });
  });
});
