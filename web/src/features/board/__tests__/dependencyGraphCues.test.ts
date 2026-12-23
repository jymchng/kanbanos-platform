import { describe, expect, it } from "vitest";
import { edgeDashPattern } from "../DependencyGraphView";

describe("dependency graph edge cues", () => {
  it("gives every edge meaning a distinct dash pattern", () => {
    const patterns = [
      edgeDashPattern("blocks"),
      edgeDashPattern("depends_on"),
      edgeDashPattern("blocks", { chained: true }),
      edgeDashPattern("blocks", { cyclic: true }),
    ];
    expect(patterns.filter(Boolean)).toHaveLength(3);
    expect(new Set(patterns).size).toBe(4);
  });

  it("keeps the meaning when colours collapse in forced-colors mode", () => {
    // The graph paints all strokes with one system colour there, so the
    // patterns must not rely on the edge colour.
    expect(edgeDashPattern("depends_on")).not.toBe(edgeDashPattern("blocks"));
    expect(edgeDashPattern("blocks", { cyclic: true })).not.toBe(edgeDashPattern("blocks", { chained: true }));
  });
});
