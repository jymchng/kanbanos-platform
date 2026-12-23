import { describe, expect, it } from "vitest";
import { contrastRatio, parseHexColor } from "@/lib/color";
import { EDGE_COLORS, GRAPH_LEGEND, GRAPH_NODE_STROKES } from "../DependencyGraphView";

// The graph is drawn on the Reading Room paper background.
const PAPER = "#F1EBDD";

describe("dependency graph colours on the paper background", () => {
  it("keeps every edge colour above the 3:1 non-text minimum", () => {
    for (const colour of Object.values(EDGE_COLORS)) {
      expect(contrastRatio(parseHexColor(colour)!, parseHexColor(PAPER)!)).toBeGreaterThanOrEqual(3);
    }
  });

  it("keeps every node outline above the 3:1 non-text minimum", () => {
    for (const colour of Object.values(GRAPH_NODE_STROKES)) {
      expect(contrastRatio(parseHexColor(colour)!, parseHexColor(PAPER)!)).toBeGreaterThanOrEqual(3);
    }
  });

  it("draws the legend from the same constants as the graph", () => {
    const nodeColors = Object.values(GRAPH_NODE_STROKES);
    const edgeColors = Object.values(EDGE_COLORS);
    expect(GRAPH_LEGEND.nodes.map((item) => item.label)).toEqual(["selected", "blocked", "cycle", "filtered out"]);
    expect(GRAPH_LEGEND.edges.map((item) => item.label)).toEqual(["blocks", "depends on", "cycle", "blocked chain"]);
    for (const item of GRAPH_LEGEND.nodes) expect(nodeColors).toContain(item.color);
    for (const item of GRAPH_LEGEND.edges) expect(edgeColors).toContain(item.color);
  });

  it("still separates the edge meanings by hue", () => {
    expect(new Set(Object.values(EDGE_COLORS)).size).toBe(Object.keys(EDGE_COLORS).length);
  });
});
