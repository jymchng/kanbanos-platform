import { describe, expect, it } from "vitest";
import type { Card, TaskDependency } from "@/lib/api";
import { buildDependencyGraph } from "../dependencyGraph";
import {
  applyGraphFilters,
  emptyGraphFilters,
  graphFiltersActive,
  readGraphFilters,
  writeGraphFilters,
} from "../dependencyGraphFilters";

function card(
  id: string,
  number: number,
  state: string,
  priority: string,
  assignee: string,
): Card {
  return {
    id,
    number,
    title: `Task ${number}`,
    type_key: "task",
    state_key: state,
    priority,
    assignee_ids: [assignee],
    version: 1,
  };
}

function dep(from: string, to: string, typeKey: string): TaskDependency {
  return { from_task_id: from, to_task_id: to, type_key: typeKey };
}

const graph = buildDependencyGraph(
  [
    card("t1", 1, "backlog", "high", "a1"),
    card("t2", 2, "review", "low", "a2"),
    card("t3", 3, "backlog", "high", "a2"),
    card("t4", 4, "done", "medium", "a1"),
  ],
  [dep("t1", "t2", "blocks"), dep("t2", "t3", "depends_on"), dep("t3", "t4", "blocks"), dep("t4", "t1", "blocks")],
);

const ids = (set: Set<string>) => [...set].sort();

describe("dependencyGraphFilters", () => {
  it("round-trips graph filters through URL params without touching board params", () => {
    const params = new URLSearchParams("view=v1&priority=high&graph_mode=hide");
    const filters = {
      stateKey: "backlog",
      assigneeId: "a2",
      priority: "high",
      edgeType: "blocks",
      mode: "hide" as const,
    };
    const written = writeGraphFilters(params, filters);
    expect(written.get("view")).toBe("v1");
    expect(written.get("priority")).toBe("high");
    expect(readGraphFilters(written)).toEqual(filters);
    expect(graphFiltersActive(filters)).toBe(true);
    expect(graphFiltersActive(emptyGraphFilters())).toBe(false);
  });

  it("combines state, assignee, priority and edge type", () => {
    const result = applyGraphFilters(graph, {
      ...emptyGraphFilters(),
      stateKey: "backlog",
      assigneeId: "a2",
      priority: "high",
      edgeType: "blocks",
    });
    expect(ids(result.matchedNodeIds)).toEqual(["t3"]);
    expect(result.empty).toBe(false);
  });

  it("limits an edge-type filter to the edges' endpoints", () => {
    const result = applyGraphFilters(graph, { ...emptyGraphFilters(), edgeType: "depends_on" });
    expect(ids(result.matchedNodeIds)).toEqual(["t2", "t3"]);
    expect(ids(result.matchedEdgeIds)).toEqual(["t3->t2"]);
  });

  it("dims unrelated nodes without removing them", () => {
    const result = applyGraphFilters(graph, { ...emptyGraphFilters(), stateKey: "backlog", mode: "dim" });
    expect(result.graph.nodes).toHaveLength(4);
    expect(ids(result.matchedNodeIds)).toEqual(["t1", "t3"]);
    expect(ids(result.dimmedNodeIds)).toEqual(["t2", "t4"]);
  });

  it("hides unrelated nodes and edges", () => {
    const result = applyGraphFilters(graph, { ...emptyGraphFilters(), stateKey: "backlog", mode: "hide" });
    expect(ids(new Set(result.graph.nodes.map((node) => node.id)))).toEqual(["t1", "t3"]);
    expect(result.graph.edges.map((edge) => edge.id)).toEqual([]);
  });

  it("reports an empty result", () => {
    const result = applyGraphFilters(graph, { ...emptyGraphFilters(), stateKey: "missing", mode: "hide" });
    expect(result.empty).toBe(true);
    expect(result.matchedNodeIds.size).toBe(0);
    expect(result.graph.nodes).toEqual([]);
    expect(result.graph.edges).toEqual([]);
    expect(ids(result.dimmedNodeIds)).toEqual(["t1", "t2", "t3", "t4"]);
  });
});
