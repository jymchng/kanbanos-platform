import type { DependencyGraph, DependencyGraphEdge, DependencyGraphNode } from "./dependencyGraph";

export type GraphFilterMode = "dim" | "hide";

export interface GraphFilters {
  stateKey: string;
  assigneeId: string;
  priority: string;
  edgeType: string;
  mode: GraphFilterMode;
}

export const GRAPH_FILTER_PARAM_KEYS = [
  "graph_state",
  "graph_assignee",
  "graph_priority",
  "graph_edge",
  "graph_mode",
] as const;

export function emptyGraphFilters(): GraphFilters {
  return { stateKey: "", assigneeId: "", priority: "", edgeType: "", mode: "dim" };
}

export function normalizeGraphFilters(input?: Partial<GraphFilters> | null): GraphFilters {
  return {
    stateKey: typeof input?.stateKey === "string" ? input.stateKey : "",
    assigneeId: typeof input?.assigneeId === "string" ? input.assigneeId : "",
    priority: typeof input?.priority === "string" ? input.priority : "",
    edgeType: typeof input?.edgeType === "string" ? input.edgeType : "",
    mode: input?.mode === "hide" ? "hide" : "dim",
  };
}

export function readGraphFilters(params: URLSearchParams): GraphFilters {
  return normalizeGraphFilters({
    stateKey: params.get("graph_state") ?? "",
    assigneeId: params.get("graph_assignee") ?? "",
    priority: params.get("graph_priority") ?? "",
    edgeType: params.get("graph_edge") ?? "",
    mode: params.get("graph_mode") === "hide" ? "hide" : "dim",
  });
}

/** Writes the graph keys onto a clone, leaving the board's own params alone. */
export function writeGraphFilters(params: URLSearchParams, filters: GraphFilters): URLSearchParams {
  const next = new URLSearchParams(params);
  const normalized = normalizeGraphFilters(filters);
  const setOrDelete = (key: string, value: string) => {
    if (value) next.set(key, value);
    else next.delete(key);
  };
  setOrDelete("graph_state", normalized.stateKey);
  setOrDelete("graph_assignee", normalized.assigneeId);
  setOrDelete("graph_priority", normalized.priority);
  setOrDelete("graph_edge", normalized.edgeType);
  setOrDelete("graph_mode", normalized.mode === "hide" ? "hide" : "");
  return next;
}

export function graphFiltersActive(filters: GraphFilters): boolean {
  return Boolean(filters.stateKey || filters.assigneeId || filters.priority || filters.edgeType);
}

export interface GraphFilterResult {
  /** The graph to render: the input in dim mode, only matches in hide mode. */
  graph: DependencyGraph;
  matchedNodeIds: Set<string>;
  matchedEdgeIds: Set<string>;
  dimmedNodeIds: Set<string>;
  dimmedEdgeIds: Set<string>;
  empty: boolean;
}

function nodeMatches(node: DependencyGraphNode, filters: GraphFilters): boolean {
  if (filters.stateKey && node.stateKey !== filters.stateKey) return false;
  if (filters.assigneeId && !node.assigneeIds.includes(filters.assigneeId)) return false;
  if (filters.priority && node.priority !== filters.priority) return false;
  return true;
}

function edgeMatches(edge: DependencyGraphEdge, filters: GraphFilters): boolean {
  return !filters.edgeType || edge.typeKey === filters.edgeType;
}

/**
 * Applies the graph filters on top of the focused/expanded graph. Node filters
 * select nodes, an edge-type filter further requires a node to touch a matching
 * edge, and dim mode keeps the rest mounted at reduced opacity while hide mode
 * removes it. Focus and expansions are never modified here.
 */
export function applyGraphFilters(graph: DependencyGraph, input: GraphFilters): GraphFilterResult {
  const filters = normalizeGraphFilters(input);
  const edgeFilterActive = Boolean(filters.edgeType);
  const edgePass = new Set(graph.edges.filter((edge) => edgeMatches(edge, filters)).map((edge) => edge.id));
  const incident = new Set<string>();
  for (const edge of graph.edges) {
    if (!edgePass.has(edge.id)) continue;
    incident.add(edge.from);
    incident.add(edge.to);
  }
  const matchedNodeIds = new Set(
    graph.nodes
      .filter((node) => nodeMatches(node, filters) && (!edgeFilterActive || incident.has(node.id)))
      .map((node) => node.id),
  );
  const matchedEdgeIds = new Set(
    graph.edges
      .filter((edge) => edgePass.has(edge.id) && matchedNodeIds.has(edge.from) && matchedNodeIds.has(edge.to))
      .map((edge) => edge.id),
  );

  const hide = filters.mode === "hide";
  const nodes = hide ? graph.nodes.filter((node) => matchedNodeIds.has(node.id)) : graph.nodes;
  const edges = hide ? graph.edges.filter((edge) => matchedEdgeIds.has(edge.id)) : graph.edges;
  return {
    graph: { nodes, edges, totalNodes: graph.totalNodes, capped: graph.capped },
    matchedNodeIds,
    matchedEdgeIds,
    dimmedNodeIds: new Set(graph.nodes.filter((node) => !matchedNodeIds.has(node.id)).map((node) => node.id)),
    dimmedEdgeIds: new Set(graph.edges.filter((edge) => !matchedEdgeIds.has(edge.id)).map((edge) => edge.id)),
    empty: matchedNodeIds.size === 0,
  };
}
