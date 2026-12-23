import { describe, expect, it } from "vitest";
import type { Card, TaskDependency } from "@/lib/api";
import {
  blockedChainHighlight,
  buildDependencyGraph,
  findCycleHighlight,
  graphEdgeLabel,
  graphNodeLabel,
  layoutDependencyGraph,
} from "../dependencyGraph";

function card(id: string, number: number, blocked = false): Card {
  return { id, number, title: `Task ${number}`, type_key: "task", state_key: "ready", version: 1, blocked };
}

function dep(from: string, to: string, typeKey = "blocks"): TaskDependency {
  return { from_task_id: from, to_task_id: to, type_key: typeKey };
}

const cards = [card("t1", 1, true), card("t2", 2), card("t3", 3, true), card("t4", 4), card("t5", 5)];
const dependencies = [
  dep("t1", "t2"),
  dep("t3", "t2", "depends_on"), // t3 depends on t2, i.e. t2 blocks t3
  dep("t3", "t4"),
  dep("t4", "t3"), // cycle t3 <-> t4
];

describe("dependencyGraph", () => {
  it("normalizes blocks and depends_on to blocker -> blocked", () => {
    const graph = buildDependencyGraph(cards, dependencies);
    expect(graph.edges.map((edge) => `${edge.from}->${edge.to}`)).toEqual([
      "t1->t2",
      "t2->t3",
      "t3->t4",
      "t4->t3",
    ]);
    expect(graph.nodes.find((node) => node.id === "t1")?.blocked).toBe(true);
    expect(graph.totalNodes).toBe(5);
    expect(graph.capped).toBe(false);
  });

  it("caps nodes in number order and drops edges outside the cap", () => {
    const graph = buildDependencyGraph(cards, dependencies, 2);
    expect(graph.nodes.map((node) => node.id)).toEqual(["t1", "t2"]);
    expect(graph.totalNodes).toBe(5);
    expect(graph.capped).toBe(true);
    expect(graph.edges.map((edge) => edge.id)).toEqual(["t1->t2"]);
  });

  it("marks nodes and edges that belong to a cycle", () => {
    const graph = buildDependencyGraph(cards, dependencies);
    const highlight = findCycleHighlight(graph);
    expect([...highlight.nodeIds].sort()).toEqual(["t3", "t4"]);
    expect([...highlight.edgeIds].sort()).toEqual(["t3->t4", "t4->t3"]);
  });

  it("walks the upstream blocked chain from the selected card", () => {
    const graph = buildDependencyGraph(cards, dependencies);
    const highlight = blockedChainHighlight(graph, "t3");
    expect([...highlight.nodeIds].sort()).toEqual(["t1", "t2", "t3", "t4"]);
    expect(highlight.edgeIds.has("t2->t3")).toBe(true);
    expect(highlight.edgeIds.has("t4->t3")).toBe(true);
    expect(highlight.edgeIds.has("t1->t2")).toBe(true);
    expect(highlight.edgeIds.has("t3->t4")).toBe(true);
  });

  it("lays out layers left to right and is deterministic", () => {
    const graph = buildDependencyGraph(cards, dependencies);
    const first = layoutDependencyGraph(graph);
    const second = layoutDependencyGraph(graph);
    expect(first.nodes.map((node) => [node.id, node.x, node.y])).toEqual(
      second.nodes.map((node) => [node.id, node.x, node.y]),
    );
    const layer = (id: string) => first.nodes.find((node) => node.id === id)!.layer;
    expect(layer("t1")).toBeLessThan(layer("t2"));
    expect(layer("t2")).toBeLessThan(layer("t3"));
    expect(first.width).toBeGreaterThan(0);
    expect(first.height).toBeGreaterThan(0);
    expect(first.edges.every((edge) => edge.path.startsWith("M "))).toBe(true);
  });

  it("labels a node with its number, state and blocked flag", () => {
    const graph = buildDependencyGraph(cards, dependencies);
    expect(graphNodeLabel(graph.nodes[0])).toBe("#1 Task 1, ready, blocked");
  });

  it("labels an edge with both card numbers and the relation", () => {
    const graph = buildDependencyGraph(cards, dependencies);
    expect(graphEdgeLabel(graph.edges.find((edge) => edge.id === "t1->t2")!, graph.nodes)).toBe("#1 blocks #2");
    expect(graphEdgeLabel(graph.edges.find((edge) => edge.id === "t2->t3")!, graph.nodes)).toBe("#2 depends on #3");
  });
});
