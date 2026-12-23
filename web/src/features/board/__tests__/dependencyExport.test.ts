import { describe, expect, it } from "vitest";
import type { DependencyGraph, DependencyGraphLayout } from "../dependencyGraph";
import type { GraphFilterResult } from "../dependencyGraphFilters";
import { buildGraphSVG, exportDimensions } from "../dependencyExport";
import type { GraphAnnotation } from "../dependencyAnnotations";

const graph: DependencyGraph = {
  nodes: [
    { id: "t1", number: 1, title: "Task 1", stateKey: "backlog", priority: "high", assigneeIds: ["a1"], blocked: false },
    { id: "t2", number: 2, title: "Task 2", stateKey: "review", priority: "low", assigneeIds: ["a2"], blocked: true },
  ],
  edges: [{ id: "t1->t2", from: "t1", to: "t2", typeKey: "blocks" }],
  totalNodes: 2,
  capped: false,
};

const layout: DependencyGraphLayout = {
  nodes: [
    { ...graph.nodes[0], x: 0, y: 0, layer: 0 },
    { ...graph.nodes[1], x: 300, y: 90, layer: 1 },
  ],
  edges: [{ ...graph.edges[0], path: "M 208 34 C 250 34, 258 124, 300 124" }],
  width: 400,
  height: 200,
  layers: 2,
};

const filterResult: GraphFilterResult = {
  graph,
  matchedNodeIds: new Set(["t1"]),
  matchedEdgeIds: new Set<string>(),
  dimmedNodeIds: new Set(["t2"]),
  dimmedEdgeIds: new Set(["t1->t2"]),
  empty: false,
};

describe("dependencyExport", () => {
  it("sizes the export for the graph plus padding and legend", () => {
    expect(exportDimensions(layout)).toEqual({ width: 464, height: 340 });
    expect(exportDimensions({ ...layout, width: 100, height: 50 })).toEqual({ width: 320, height: 220 });
  });

  it("includes visible notes and omits them when hidden", () => {
    const note: GraphAnnotation = {
      id: "n1", boardId: "b1", targetType: "node", targetId: "t1",
      text: "needs the API first", authorId: "u1", authorName: "Ada", createdAt: "2026-01-01T00:00:00Z", updatedAt: "2026-01-01T00:00:00Z",
    resolved: false,
    resolvedAt: "",
    replies: [],
    };
    const base = {
      layout,
      cycles: { nodeIds: new Set<string>(), edgeIds: new Set<string>() },
      chain: { nodeIds: new Set<string>(), edgeIds: new Set<string>() },
      selectedId: "t1",
      filterResult,
      filters: { stateKey: "", assigneeId: "", priority: "", edgeType: "", mode: "dim" as const },
      annotations: [note],
    };
    const shown = buildGraphSVG({ ...base, showAnnotations: true });
    expect(shown).toContain("needs the API first");
    expect(shown).toContain("1 notes");
    const hidden = buildGraphSVG({ ...base, showAnnotations: false });
    expect(hidden).not.toContain("needs the API first");
  });

  it("renders the current view and a matching legend", () => {
    const svg = buildGraphSVG({
      layout,
      cycles: { nodeIds: new Set(["t2"]), edgeIds: new Set(["t1->t2"]) },
      chain: { nodeIds: new Set(["t1"]), edgeIds: new Set<string>() },
      selectedId: "t1",
      filterResult,
      filters: { stateKey: "backlog", assigneeId: "", priority: "", edgeType: "blocks", mode: "hide" },
      focusLabel: "#1",
    });
    expect(svg).toContain('width="464"');
    expect(svg).toContain('height="340"');
    expect(svg).toContain("Board dependency graph");
    expect(svg).toContain("Focus: #1 · state=backlog · edge=blocks · mode=hide");
    expect(svg).toContain(">Task 1<");
    expect(svg).toContain("CYCLE");
    for (const label of ["selected", "blocked", "cycle", "blocks", "depends on", "blocked chain"]) {
      expect(svg).toContain(label);
    }
  });
});
