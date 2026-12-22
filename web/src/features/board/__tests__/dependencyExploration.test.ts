import { describe, expect, it } from "vitest";
import type { Card, TaskDependency } from "@/lib/api";
import { buildDependencyGraph } from "../dependencyGraph";
import {
  breadcrumbPath,
  isExpanded,
  neighborIds,
  subgraphOf,
  toggleExpansion,
  visibleClosure,
  type ExpansionMap,
} from "../dependencyExploration";

function card(id: string, number: number): Card {
  return { id, number, title: `Task ${number}`, type_key: "task", state_key: "ready", version: 1 };
}

function dep(from: string, to: string): TaskDependency {
  return { from_task_id: from, to_task_id: to, type_key: "blocks" };
}

const cards = [card("t1", 1), card("t2", 2), card("t3", 3), card("t4", 4), card("t5", 5)];
const dependencies = [dep("t1", "t2"), dep("t2", "t3"), dep("t3", "t4")];
const graph = buildDependencyGraph(cards, dependencies);

describe("dependencyExploration", () => {
  it("finds direct neighbors in each direction", () => {
    expect(neighborIds(graph, "t3", "upstream")).toEqual(["t2"]);
    expect(neighborIds(graph, "t3", "downstream")).toEqual(["t4"]);
    expect(neighborIds(graph, "t1", "upstream")).toEqual([]);
  });

  it("caches an expansion until it is collapsed", () => {
    let expansions: ExpansionMap = {};
    expect(isExpanded(expansions, "t2", "upstream")).toBe(false);
    expansions = toggleExpansion(expansions, "t2", "upstream");
    expect(isExpanded(expansions, "t2", "upstream")).toBe(true);
    expansions = toggleExpansion(expansions, "t2", "upstream");
    expect(isExpanded(expansions, "t2", "upstream")).toBe(false);
    expect(expansions).toEqual({});
  });

  it("respects depth and hides unrelated nodes", () => {
    let expansions: ExpansionMap = {};
    expansions = toggleExpansion(expansions, "t2", "upstream");
    expansions = toggleExpansion(expansions, "t2", "downstream");

    const shallow = visibleClosure(graph, "t2", expansions, 1);
    expect([...shallow.nodeIds].sort()).toEqual(["t1", "t2", "t3"]);
    expect(shallow.nodeIds.has("t5")).toBe(false);

    // t3 has not been expanded yet, so another hop changes nothing.
    expect([...visibleClosure(graph, "t2", expansions, 2).nodeIds].sort()).toEqual(["t1", "t2", "t3"]);

    expansions = toggleExpansion(expansions, "t3", "downstream");
    expect([...visibleClosure(graph, "t2", expansions, 1).nodeIds].sort()).toEqual(["t1", "t2", "t3"]);
    expect([...visibleClosure(graph, "t2", expansions, 2).nodeIds].sort()).toEqual(["t1", "t2", "t3", "t4"]);
  });

  it("enforces the node cap across expansions", () => {
    let expansions: ExpansionMap = {};
    expansions = toggleExpansion(expansions, "t2", "upstream");
    expansions = toggleExpansion(expansions, "t2", "downstream");
    const visible = visibleClosure(graph, "t2", expansions, 5, 2);
    expect(visible.nodeIds.size).toBe(2);
    expect(visible.capped).toBe(true);
    expect(visible.hidden).toBe(graph.nodes.length - 2);
    expect(subgraphOf(graph, visible).nodes).toHaveLength(2);
  });

  it("builds a breadcrumb along the visible path", () => {
    let expansions: ExpansionMap = {};
    for (const id of ["t1", "t2", "t3"]) expansions = toggleExpansion(expansions, id, "downstream");
    const visible = visibleClosure(graph, "t1", expansions, 5);
    expect(breadcrumbPath(graph, "t1", "t4", visible.nodeIds).map((node) => node.number)).toEqual([1, 2, 3, 4]);
    expect(breadcrumbPath(graph, "t1", "t5", visible.nodeIds).map((node) => node.number)).toEqual([1]);
  });
});
