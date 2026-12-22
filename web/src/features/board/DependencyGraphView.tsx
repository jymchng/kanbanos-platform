import { useMemo, useRef, useState } from "react";
import type { Card, TaskDependency } from "@/lib/api";
import { Badge } from "@/components/ui/Badge";
import { Button } from "@/components/ui/Button";
import { EmptyState } from "@/components/ui/EmptyState";
import { Select } from "@/components/ui/Select";
import {
  GRAPH_NODE_HEIGHT,
  GRAPH_NODE_WIDTH,
  blockedChainHighlight,
  buildDependencyGraph,
  findCycleHighlight,
  graphNodeLabel,
  layoutDependencyGraph,
  shortGraphTitle,
} from "./dependencyGraph";
import {
  breadcrumbPath,
  isExpanded,
  subgraphOf,
  toggleExpansion,
  visibleClosure,
  type ExpansionMap,
} from "./dependencyExploration";

export interface DependencyGraphViewProps {
  /** Cards after the board filters have been applied. */
  cards: Card[];
  dependencies?: TaskDependency[];
  onOpenCard?: (cardId: string) => void;
  filtersActive?: boolean;
  onClearFilters?: () => void;
}

interface ViewTransform {
  x: number;
  y: number;
  scale: number;
}

const MIN_SCALE = 0.25;
const MAX_SCALE = 2.5;

function clampScale(value: number): number {
  return Math.min(MAX_SCALE, Math.max(MIN_SCALE, value));
}

/**
 * Read-only dependency graph over the board snapshot: cards are nodes and
 * `blocks`/`depends_on` relationships are directed edges. Pan with drag, zoom
 * with the wheel or the controls, and click a node to open its task.
 */
export function DependencyGraphView({
  cards,
  dependencies = [],
  onOpenCard,
  filtersActive,
  onClearFilters,
}: DependencyGraphViewProps) {
  const graph = useMemo(() => buildDependencyGraph(cards, dependencies), [cards, dependencies]);
  const [selectedId, setSelectedId] = useState<string | null>(null);
  const [focusRootId, setFocusRootId] = useState<string | null>(null);
  const [expansions, setExpansions] = useState<ExpansionMap>({});
  const [depth, setDepth] = useState(2);
  const visible = useMemo(() => {
    if (focusRootId) return visibleClosure(graph, focusRootId, expansions, depth);
    return {
      nodeIds: new Set(graph.nodes.map((node) => node.id)),
      edgeIds: new Set(graph.edges.map((edge) => edge.id)),
      capped: graph.capped,
      hidden: 0,
    };
  }, [graph, focusRootId, expansions, depth]);
  const shownGraph = useMemo(() => subgraphOf(graph, visible), [graph, visible]);
  const layout = useMemo(() => layoutDependencyGraph(shownGraph), [shownGraph]);
  const cycles = useMemo(() => findCycleHighlight(shownGraph), [shownGraph]);
  const chain = useMemo(() => blockedChainHighlight(shownGraph, selectedId), [shownGraph, selectedId]);
  const breadcrumb = useMemo(
    () => breadcrumbPath(graph, focusRootId, selectedId, visible.nodeIds),
    [graph, focusRootId, selectedId, visible.nodeIds],
  );
  const selectedNode = selectedId ? graph.nodes.find((node) => node.id === selectedId) : undefined;
  const [view, setView] = useState<ViewTransform>({ x: 32, y: 32, scale: 1 });
  const drag = useRef<{ pointerId: number; x: number; y: number; startX: number; startY: number } | null>(null);

  const zoom = (factor: number) => {
    setView((current) => ({ ...current, scale: clampScale(current.scale * factor) }));
  };

  if (graph.nodes.length === 0) {
    return (
      <div className="flex h-full items-center justify-center p-6">
        <EmptyState
          title="No cards to graph"
          description="Create or un-filter cards to see their dependencies."
          action={
            filtersActive && onClearFilters ? (
              <Button variant="secondary" onClick={onClearFilters}>
                Clear filters
              </Button>
            ) : undefined
          }
        />
      </div>
    );
  }

  const marker = (id: string, color: string) => (
    <marker id={id} key={id} viewBox="0 0 10 10" refX="9" refY="5" markerWidth="7" markerHeight="7" orient="auto-start-reverse">
      <path d="M 0 0 L 10 5 L 0 10 z" fill={color} />
    </marker>
  );

  return (
    <div className="flex min-h-0 flex-1 flex-col gap-3 p-4">
      <div className="flex flex-wrap items-center gap-2">
        <Badge variant="indigo">{shownGraph.nodes.length} cards</Badge>
        <Badge variant="slate">{shownGraph.edges.length} dependency links</Badge>
        {cycles.nodeIds.size > 0 ? <Badge variant="red">{cycles.nodeIds.size} in cycles</Badge> : null}
        {selectedId && chain.nodeIds.size > 1 ? (
          <Badge variant="amber">{chain.nodeIds.size - 1} upstream blockers</Badge>
        ) : null}
        {focusRootId ? <Badge variant="purple">{visible.hidden} hidden by focus</Badge> : null}
        <div className="ml-auto flex items-center gap-1">
          <Button size="sm" variant="outline" aria-label="Zoom out" onClick={() => zoom(0.8)}>
            −
          </Button>
          <span className="w-12 text-center font-mono text-[11px] text-slate-400">
            {Math.round(view.scale * 100)}%
          </span>
          <Button size="sm" variant="outline" aria-label="Zoom in" onClick={() => zoom(1.25)}>
            +
          </Button>
          <Button size="sm" variant="ghost" onClick={() => setView({ x: 32, y: 32, scale: 1 })}>
            Reset
          </Button>
        </div>
      </div>

      {focusRootId ? (
        <div className="flex flex-wrap items-center gap-2 rounded-md border border-indigo-900/60 bg-indigo-950/20 px-2 py-1.5">
          <nav aria-label="Dependency focus breadcrumb" className="flex min-w-0 flex-wrap items-center gap-1 text-xs">
            <button
              type="button"
              className="rounded px-1 text-slate-400 hover:bg-slate-800 hover:text-slate-200"
              onClick={() => setFocusRootId(null)}
            >
              Board
            </button>
            {breadcrumb.map((node) => (
              <span key={node.id} className="flex items-center gap-1">
                <span className="text-slate-600">/</span>
                <button
                  type="button"
                  className="max-w-40 truncate rounded px-1 text-slate-300 hover:bg-slate-800 hover:text-slate-100"
                  title={node.title}
                  onClick={() => {
                    setFocusRootId(node.id);
                    setSelectedId(node.id);
                  }}
                >
                  #{node.number}
                </button>
              </span>
            ))}
          </nav>
          {selectedId ? (
            <div className="ml-auto flex flex-wrap items-center gap-1">
              <Button
                size="sm"
                variant={isExpanded(expansions, selectedId, "upstream") ? "primary" : "outline"}
                onClick={() => setExpansions((current) => toggleExpansion(current, selectedId, "upstream"))}
              >
                {isExpanded(expansions, selectedId, "upstream") ? "Collapse" : "Expand"} upstream
              </Button>
              <Button
                size="sm"
                variant={isExpanded(expansions, selectedId, "downstream") ? "primary" : "outline"}
                onClick={() => setExpansions((current) => toggleExpansion(current, selectedId, "downstream"))}
              >
                {isExpanded(expansions, selectedId, "downstream") ? "Collapse" : "Expand"} downstream
              </Button>
              <Select
                aria-label="Expansion depth"
                value={String(depth)}
                onChange={(event) => setDepth(Number(event.target.value))}
                className="w-28"
              >
                {[1, 2, 3, 4, 5].map((value) => (
                  <option key={value} value={value}>
                    {value} hop{value === 1 ? "" : "s"}
                  </option>
                ))}
                <option value={99}>All hops</option>
              </Select>
              <Button size="sm" variant="ghost" onClick={() => setFocusRootId(null)}>
                Exit focus
              </Button>
            </div>
          ) : (
            <span className="ml-auto text-[11px] text-slate-500">Select a card to expand it.</span>
          )}
        </div>
      ) : selectedNode ? (
        <div className="flex items-center gap-2 text-xs text-slate-400">
          <span className="min-w-0 truncate">
            Selected <span className="text-slate-200">#{selectedNode.number} {selectedNode.title}</span>
          </span>
          <Button size="sm" variant="outline" onClick={() => setFocusRootId(selectedId)}>
            Focus
          </Button>
        </div>
      ) : null}

      {visible.capped ? (
        <p className="rounded border border-amber-900/60 bg-amber-950/30 px-3 py-2 text-xs text-amber-200">
          Showing {shownGraph.nodes.length} of {graph.totalNodes} cards (the graph is capped). Use the board filters or
          collapse expansions to narrow it.
        </p>
      ) : null}

      {shownGraph.edges.length === 0 ? (
        <div className="flex flex-1 items-center justify-center">
          <EmptyState
            title="No dependencies yet"
            description="Link cards with blocks or depends_on from the task drawer to draw the graph."
          />
        </div>
      ) : (
        <div
          className="relative min-h-[420px] flex-1 cursor-grab overflow-hidden rounded-md border border-slate-800 bg-slate-950 active:cursor-grabbing"
          onPointerDown={(event) => {
            if (event.button !== 0) return;
            drag.current = {
              pointerId: event.pointerId,
              x: event.clientX,
              y: event.clientY,
              startX: view.x,
              startY: view.y,
            };
            event.currentTarget.setPointerCapture(event.pointerId);
          }}
          onPointerMove={(event) => {
            const current = drag.current;
            if (!current || current.pointerId !== event.pointerId) return;
            setView((v) => ({
              ...v,
              x: current.startX + event.clientX - current.x,
              y: current.startY + event.clientY - current.y,
            }));
          }}
          onPointerUp={(event) => {
            if (drag.current?.pointerId === event.pointerId) drag.current = null;
          }}
          onPointerCancel={() => {
            drag.current = null;
          }}
          onWheel={(event) => {
            event.preventDefault();
            setView((current) => ({ ...current, scale: clampScale(current.scale - event.deltaY * 0.001) }));
          }}
        >
          <svg className="h-full w-full" role="img" aria-label="Task dependency graph">
            <defs>
              {marker("dep-arrow", "#475569")}
              {marker("dep-arrow-cycle", "#ef4444")}
              {marker("dep-arrow-chain", "#f59e0b")}
            </defs>
            <g transform={`translate(${view.x} ${view.y}) scale(${view.scale})`}>
              {layout.edges.map((edge) => {
                const cyclic = cycles.edgeIds.has(edge.id);
                const chained = chain.edgeIds.has(edge.id);
                const stroke = cyclic ? "#ef4444" : chained ? "#f59e0b" : "#475569";
                return (
                  <path
                    key={edge.id}
                    d={edge.path}
                    fill="none"
                    stroke={stroke}
                    strokeWidth={cyclic || chained ? 2.5 : 1.5}
                    markerEnd={`url(#${cyclic ? "dep-arrow-cycle" : chained ? "dep-arrow-chain" : "dep-arrow"})`}
                  />
                );
              })}
              {layout.nodes.map((node) => {
                const cyclic = cycles.nodeIds.has(node.id);
                const chained = chain.nodeIds.has(node.id);
                const selected = node.id === selectedId;
                const stroke = selected ? "#818cf8" : cyclic ? "#ef4444" : chained ? "#f59e0b" : node.blocked ? "#d97706" : "#334155";
                const fill = selected ? "#1e1b4b" : cyclic ? "#450a0a" : chained ? "#451a03" : node.blocked ? "#422006" : "#0f172a";
                return (
                  <g
                    key={node.id}
                    transform={`translate(${node.x} ${node.y})`}
                    role="button"
                    tabIndex={0}
                    aria-label={graphNodeLabel(node)}
                    className="cursor-pointer outline-none"
                    onClick={() => {
                      setSelectedId(node.id);
                      onOpenCard?.(node.id);
                    }}
                    onKeyDown={(event) => {
                      if (event.key !== "Enter" && event.key !== " ") return;
                      event.preventDefault();
                      setSelectedId(node.id);
                      onOpenCard?.(node.id);
                    }}
                  >
                    <rect
                      width={GRAPH_NODE_WIDTH}
                      height={GRAPH_NODE_HEIGHT}
                      rx={8}
                      fill={fill}
                      stroke={stroke}
                      strokeWidth={selected || cyclic || chained ? 2.5 : 1.2}
                    />
                    <text x={12} y={20} fill="#94a3b8" fontSize={11} fontFamily="monospace">
                      #{node.number} · {node.stateKey}
                    </text>
                    <text x={12} y={40} fill="#e2e8f0" fontSize={13}>
                      {shortGraphTitle(node.title)}
                    </text>
                    {node.blocked ? (
                      <text x={12} y={58} fill="#fbbf24" fontSize={10} fontWeight={700}>
                        BLOCKED
                      </text>
                    ) : null}
                    {cyclic ? (
                      <text x={GRAPH_NODE_WIDTH - 12} y={58} textAnchor="end" fill="#f87171" fontSize={10} fontWeight={700}>
                        CYCLE
                      </text>
                    ) : null}
                  </g>
                );
              })}
            </g>
          </svg>
        </div>
      )}

      <div className="flex flex-wrap items-center gap-x-4 gap-y-1 text-[11px] text-slate-500">
        <span className="flex items-center gap-1"><span className="h-2 w-2 rounded-full bg-red-500" /> cycle</span>
        <span className="flex items-center gap-1"><span className="h-2 w-2 rounded-full bg-amber-500" /> blocked chain</span>
        <span className="flex items-center gap-1"><span className="h-2 w-2 rounded-full bg-indigo-400" /> selected</span>
        <span className="ml-auto">Click a card to open it · drag to pan · wheel to zoom</span>
      </div>
    </div>
  );
}
