import { MAX_GRAPH_NODES, type DependencyGraph, type DependencyGraphEdge, type DependencyGraphNode } from "./dependencyGraph";

export type ExplorationDirection = "upstream" | "downstream";

export interface NodeExpansion {
  upstream?: boolean;
  downstream?: boolean;
}

/** Cached expansion requests, keyed by node id. */
export type ExpansionMap = Record<string, NodeExpansion>;

export interface VisibleGraph {
  nodeIds: Set<string>;
  edgeIds: Set<string>;
  capped: boolean;
  hidden: number;
}

export function isExpanded(expansions: ExpansionMap, nodeId: string, direction: ExplorationDirection): boolean {
  return Boolean(expansions[nodeId]?.[direction]);
}

/** Toggle one direction and keep the cache entry only while it has a request. */
export function toggleExpansion(
  expansions: ExpansionMap,
  nodeId: string,
  direction: ExplorationDirection,
): ExpansionMap {
  const current = expansions[nodeId] ?? {};
  const nextEntry = { ...current, [direction]: !current[direction] };
  const next = { ...expansions };
  if (!nextEntry.upstream && !nextEntry.downstream) delete next[nodeId];
  else next[nodeId] = nextEntry;
  return next;
}

/** Restricts a graph to an already-computed visible set. */
export function subgraphOf(graph: DependencyGraph, visible: VisibleGraph): DependencyGraph {
  return {
    nodes: graph.nodes.filter((node) => visible.nodeIds.has(node.id)),
    edges: graph.edges.filter((edge) => visible.edgeIds.has(edge.id)),
    totalNodes: graph.totalNodes,
    capped: visible.capped || graph.capped,
  };
}

function directionEdges(
  graph: DependencyGraph,
  nodeId: string,
  direction: ExplorationDirection,
): DependencyGraphEdge[] {
  return graph.edges.filter((edge) =>
    direction === "upstream" ? edge.to === nodeId : edge.from === nodeId,
  );
}

/** Direct neighbors of a node in one direction, in card-number order. */
export function neighborIds(
  graph: DependencyGraph,
  nodeId: string,
  direction: ExplorationDirection,
): string[] {
  const byId = new Map(graph.nodes.map((node) => [node.id, node]));
  const ids = new Set<string>();
  for (const edge of directionEdges(graph, nodeId, direction)) {
    ids.add(direction === "upstream" ? edge.from : edge.to);
  }
  return [...ids].sort((a, b) => (byId.get(a)?.number ?? 0) - (byId.get(b)?.number ?? 0));
}

/**
 * Recomputes what focus mode shows from the cached expansions. Only directions
 * the user has expanded are followed, and never past `depth` hops from the
 * root. The node cap is applied while walking, so expansions can never exceed
 * it.
 */
export function visibleClosure(
  graph: DependencyGraph,
  rootId: string | null,
  expansions: ExpansionMap,
  depth: number,
  cap = MAX_GRAPH_NODES,
): VisibleGraph {
  const limit = Math.max(0, cap);
  if (!rootId || !graph.nodes.some((node) => node.id === rootId)) {
    return {
      nodeIds: new Set(graph.nodes.map((node) => node.id)),
      edgeIds: new Set(graph.edges.map((edge) => edge.id)),
      capped: false,
      hidden: 0,
    };
  }

  const nodeIds = new Set([rootId]);
  const queue: Array<{ id: string; hops: number }> = [{ id: rootId, hops: 0 }];
  const maxDepth = Math.max(0, depth);
  // Build both adjacency lists once; scanning every edge for every visited
  // node made a wide expansion quadratic in edges.
  const incoming = new Map<string, DependencyGraphEdge[]>();
  const outgoing = new Map<string, DependencyGraphEdge[]>();
  for (const edge of graph.edges) {
    const inList = incoming.get(edge.to) ?? [];
    inList.push(edge);
    incoming.set(edge.to, inList);
    const outList = outgoing.get(edge.from) ?? [];
    outList.push(edge);
    outgoing.set(edge.from, outList);
  }
  let capped = false;
  while (queue.length > 0) {
    const { id, hops } = queue.shift()!;
    if (hops >= maxDepth) continue;
    for (const direction of ["upstream", "downstream"] as const) {
      if (!isExpanded(expansions, id, direction)) continue;
      const adjacent = direction === "upstream" ? incoming.get(id) : outgoing.get(id);
      for (const edge of adjacent ?? []) {
        const next = direction === "upstream" ? edge.from : edge.to;
        if (nodeIds.has(next)) continue;
        if (nodeIds.size >= limit) {
          capped = true;
          continue;
        }
        nodeIds.add(next);
        queue.push({ id: next, hops: hops + 1 });
      }
    }
  }
  const edgeIds = new Set(
    graph.edges.filter((edge) => nodeIds.has(edge.from) && nodeIds.has(edge.to)).map((edge) => edge.id),
  );
  return { nodeIds, edgeIds, capped, hidden: graph.nodes.length - nodeIds.size };
}

/**
 * Shortest visible path from the focus root to the selected node, rendered as
 * a breadcrumb. Returns just the root when the selection is not reachable.
 */
export function breadcrumbPath(
  graph: DependencyGraph,
  rootId: string | null,
  selectedId: string | null,
  visible: Set<string>,
): DependencyGraphNode[] {
  const byId = new Map(graph.nodes.map((node) => [node.id, node]));
  if (!rootId || !byId.has(rootId)) return [];
  if (!selectedId || selectedId === rootId || !visible.has(selectedId)) return [byId.get(rootId)!];

  const adjacency = new Map<string, string[]>();
  for (const edge of graph.edges) {
    if (!visible.has(edge.from) || !visible.has(edge.to)) continue;
    adjacency.set(edge.from, [...(adjacency.get(edge.from) ?? []), edge.to]);
    adjacency.set(edge.to, [...(adjacency.get(edge.to) ?? []), edge.from]);
  }
  const parent = new Map<string, string>();
  const queue = [rootId];
  const seen = new Set([rootId]);
  while (queue.length > 0) {
    const current = queue.shift()!;
    if (current === selectedId) break;
    for (const next of adjacency.get(current) ?? []) {
      if (seen.has(next)) continue;
      seen.add(next);
      parent.set(next, current);
      queue.push(next);
    }
  }
  if (!seen.has(selectedId)) return [byId.get(rootId)!];
  const path: DependencyGraphNode[] = [];
  for (let current: string | undefined = selectedId; current; current = parent.get(current)) {
    const node = byId.get(current);
    if (node) path.push(node);
    if (current === rootId) break;
  }
  return path.reverse();
}
