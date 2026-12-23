import type { Card, TaskDependency } from "@/lib/api";

/** Above this the graph is capped; the card is still listed by its count. */
export const MAX_GRAPH_NODES = 200;

export interface DependencyGraphNode {
  id: string;
  number: number;
  title: string;
  stateKey: string;
  priority: string;
  assigneeIds: string[];
  blocked: boolean;
}

export interface DependencyGraphEdge {
  id: string;
  from: string;
  to: string;
  typeKey: string;
}

export interface DependencyGraph {
  nodes: DependencyGraphNode[];
  edges: DependencyGraphEdge[];
  totalNodes: number;
  capped: boolean;
}

export interface GraphHighlight {
  nodeIds: Set<string>;
  edgeIds: Set<string>;
}

/**
 * Normalizes a stored relationship to the directed blocker -> blocked edge.
 * `blocks` already points that way; `depends_on` is the same edge stated from
 * the other side.
 */
export function dependencyEnds(dep: TaskDependency): { from: string; to: string } {
  if (dep.type_key === "depends_on") {
    return { from: dep.to_task_id, to: dep.from_task_id };
  }
  return { from: dep.from_task_id, to: dep.to_task_id };
}

/**
 * Builds the graph from the board snapshot's cards plus its dependency edges.
 * Cards are capped in number order so a large board stays bounded; edges with
 * an endpoint outside the cap are dropped.
 */
export function buildDependencyGraph(
  cards: Card[],
  dependencies: TaskDependency[] = [],
  cap = MAX_GRAPH_NODES,
): DependencyGraph {
  const limit = Math.max(0, cap);
  const kept = [...cards].sort((a, b) => a.number - b.number).slice(0, limit);
  const keptIds = new Set(kept.map((card) => card.id));
  const nodes = kept.map((card) => ({
    id: card.id,
    number: card.number,
    title: card.title,
    stateKey: card.state_key,
    priority: card.priority ?? "",
    assigneeIds: card.assignee_ids ?? [],
    blocked: Boolean(card.blocked),
  }));

  const edges: DependencyGraphEdge[] = [];
  const seen = new Set<string>();
  for (const dep of dependencies) {
    const { from, to } = dependencyEnds(dep);
    if (from === to || !keptIds.has(from) || !keptIds.has(to)) continue;
    const id = `${from}->${to}`;
    if (seen.has(id)) continue;
    seen.add(id);
    edges.push({ id, from, to, typeKey: dep.type_key });
  }

  return { nodes, edges, totalNodes: cards.length, capped: cards.length > limit };
}

/**
 * Tarjan SCC over the capped graph. A node is in a cycle when its component
 * has more than one node or it has a self edge; an edge is highlighted only
 * when both ends are in the same cyclic component.
 */
export function findCycleHighlight(graph: DependencyGraph): GraphHighlight {
  const adjacency = new Map<string, string[]>(graph.nodes.map((node) => [node.id, []]));
  for (const edge of graph.edges) adjacency.get(edge.from)?.push(edge.to);

  let index = 0;
  const indices = new Map<string, number>();
  const low = new Map<string, number>();
  const stack: string[] = [];
  const onStack = new Set<string>();
  const componentOf = new Map<string, number>();
  const componentSize: number[] = [];

  const visit = (node: string) => {
    indices.set(node, index);
    low.set(node, index);
    index += 1;
    stack.push(node);
    onStack.add(node);
    for (const next of adjacency.get(node) ?? []) {
      if (!indices.has(next)) {
        visit(next);
        low.set(node, Math.min(low.get(node)!, low.get(next)!));
      } else if (onStack.has(next)) {
        low.set(node, Math.min(low.get(node)!, indices.get(next)!));
      }
    }
    if (low.get(node) !== indices.get(node)) return;
    const component = componentSize.length;
    let size = 0;
    for (;;) {
      const member = stack.pop()!;
      onStack.delete(member);
      componentOf.set(member, component);
      size += 1;
      if (member === node) break;
    }
    componentSize.push(size);
  };
  for (const node of graph.nodes) if (!indices.has(node.id)) visit(node.id);

  const cyclic = new Set<number>();
  componentSize.forEach((size, component) => {
    if (size > 1) cyclic.add(component);
  });
  for (const edge of graph.edges) {
    if (edge.from === edge.to && componentOf.get(edge.from) !== undefined) {
      cyclic.add(componentOf.get(edge.from)!);
    }
  }

  const nodeIds = new Set<string>();
  for (const node of graph.nodes) {
    const component = componentOf.get(node.id);
    if (component !== undefined && cyclic.has(component)) nodeIds.add(node.id);
  }
  const edgeIds = new Set<string>();
  for (const edge of graph.edges) {
    const a = componentOf.get(edge.from);
    if (a !== undefined && a === componentOf.get(edge.to) && cyclic.has(a)) edgeIds.add(edge.id);
  }
  return { nodeIds, edgeIds };
}

/**
 * Highlights the selected card and the chain of tasks blocking it, walking
 * incoming edges recursively. Selecting an unblocked card just highlights it.
 */
export function blockedChainHighlight(graph: DependencyGraph, selectedId: string | null): GraphHighlight {
  const nodeIds = new Set<string>();
  const edgeIds = new Set<string>();
  if (!selectedId || !graph.nodes.some((node) => node.id === selectedId)) return { nodeIds, edgeIds };

  const incoming = new Map<string, DependencyGraphEdge[]>();
  for (const edge of graph.edges) {
    const list = incoming.get(edge.to) ?? [];
    list.push(edge);
    incoming.set(edge.to, list);
  }
  const queue = [selectedId];
  nodeIds.add(selectedId);
  while (queue.length > 0) {
    const current = queue.shift()!;
    for (const edge of incoming.get(current) ?? []) {
      edgeIds.add(edge.id);
      if (!nodeIds.has(edge.from)) {
        nodeIds.add(edge.from);
        queue.push(edge.from);
      }
    }
  }
  return { nodeIds, edgeIds };
}

export const GRAPH_NODE_WIDTH = 208;
export const GRAPH_NODE_HEIGHT = 68;
export const GRAPH_X_GAP = 90;
export const GRAPH_Y_GAP = 30;

export interface LaidOutNode extends DependencyGraphNode {
  x: number;
  y: number;
  layer: number;
}

export interface LaidOutEdge extends DependencyGraphEdge {
  path: string;
}

export interface DependencyGraphLayout {
  nodes: LaidOutNode[];
  edges: LaidOutEdge[];
  width: number;
  height: number;
  layers: number;
}

/**
 * Deterministic layered layout. Roots sit in layer 0 and every edge pushes its
 * target at least one layer right; nodes left over from a cycle get a layer
 * after their already-placed predecessors. Within a layer nodes are ordered by
 * card number.
 */
export function layoutDependencyGraph(graph: DependencyGraph): DependencyGraphLayout {
  const indegree = new Map<string, number>(graph.nodes.map((node) => [node.id, 0]));
  const outgoing = new Map<string, DependencyGraphEdge[]>();
  const incoming = new Map<string, DependencyGraphEdge[]>();
  for (const edge of graph.edges) {
    indegree.set(edge.to, (indegree.get(edge.to) ?? 0) + 1);
    const outList = outgoing.get(edge.from) ?? [];
    outList.push(edge);
    outgoing.set(edge.from, outList);
    const inList = incoming.get(edge.to) ?? [];
    inList.push(edge);
    incoming.set(edge.to, inList);
  }

  const layer = new Map<string, number>();
  const queue = graph.nodes
    .filter((node) => (indegree.get(node.id) ?? 0) === 0)
    .sort((a, b) => a.number - b.number)
    .map((node) => node.id);
  while (queue.length > 0) {
    const current = queue.shift()!;
    const currentLayer = layer.get(current) ?? 0;
    for (const edge of outgoing.get(current) ?? []) {
      layer.set(edge.to, Math.max(layer.get(edge.to) ?? 0, currentLayer + 1));
      const left = (indegree.get(edge.to) ?? 1) - 1;
      indegree.set(edge.to, left);
      if (left === 0) queue.push(edge.to);
    }
  }
  // Cycle members never reach indegree 0; place them after any known blocker.
  for (const node of [...graph.nodes].sort((a, b) => a.number - b.number)) {
    if (layer.has(node.id)) continue;
    let next = 0;
    for (const edge of incoming.get(node.id) ?? []) {
      if (layer.has(edge.from)) next = Math.max(next, layer.get(edge.from)! + 1);
    }
    layer.set(node.id, next);
  }

  const grouped = new Map<number, DependencyGraphNode[]>();
  for (const node of graph.nodes) {
    const l = layer.get(node.id) ?? 0;
    const list = grouped.get(l) ?? [];
    list.push(node);
    grouped.set(l, list);
  }
  let maxLayer = 0;
  let maxRows = 0;
  const nodes: LaidOutNode[] = [];
  for (const [l, list] of [...grouped.entries()].sort((a, b) => a[0] - b[0])) {
    list.sort((a, b) => a.number - b.number);
    maxLayer = Math.max(maxLayer, l);
    maxRows = Math.max(maxRows, list.length);
    list.forEach((node, row) => {
      nodes.push({
        ...node,
        layer: l,
        x: l * (GRAPH_NODE_WIDTH + GRAPH_X_GAP),
        y: row * (GRAPH_NODE_HEIGHT + GRAPH_Y_GAP),
      });
    });
  }
  const position = new Map(nodes.map((node) => [node.id, node]));
  const edges: LaidOutEdge[] = graph.edges.map((edge) => {
    const from = position.get(edge.from)!;
    const to = position.get(edge.to)!;
    const x1 = from.x + GRAPH_NODE_WIDTH;
    const y1 = from.y + GRAPH_NODE_HEIGHT / 2;
    const x2 = to.x;
    const y2 = to.y + GRAPH_NODE_HEIGHT / 2;
    const bend = Math.max(30, Math.abs(x2 - x1) / 2);
    return {
      ...edge,
      path: `M ${x1} ${y1} C ${x1 + bend} ${y1}, ${x2 - bend} ${y2}, ${x2} ${y2}`,
    };
  });
  return {
    nodes,
    edges,
    width: (maxLayer + 1) * (GRAPH_NODE_WIDTH + GRAPH_X_GAP) - GRAPH_X_GAP,
    height: maxRows * (GRAPH_NODE_HEIGHT + GRAPH_Y_GAP) - GRAPH_Y_GAP,
    layers: maxLayer + 1,
  };
}

export function shortGraphTitle(title: string, max = 30): string {
  return title.length <= max ? title : `${title.slice(0, Math.max(0, max - 1))}…`;
}

export function cardNumberById(graph: DependencyGraph, id: string): number | undefined {
  return graph.nodes.find((node) => node.id === id)?.number;
}

export function graphNodeLabel(node: DependencyGraphNode): string {
  return `#${node.number} ${node.title}, ${node.stateKey}${node.blocked ? ", blocked" : ""}`;
}

/** Accessible name for a directed dependency edge. */
export function graphEdgeLabel(edge: DependencyGraphEdge, nodes: DependencyGraphNode[]): string {
  const byId = new Map(nodes.map((node) => [node.id, node]));
  const from = byId.get(edge.from);
  const to = byId.get(edge.to);
  const relation = edge.typeKey === "depends_on" ? "depends on" : "blocks";
  return `#${from?.number ?? edge.from} ${relation} #${to?.number ?? edge.to}`;
}
