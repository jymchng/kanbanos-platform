import {
  useEffect,
  useId,
  useMemo,
  useRef,
  useState,
  type KeyboardEvent as ReactKeyboardEvent,
  type PointerEvent as ReactPointerEvent,
} from "react";
import { useSearchParams } from "react-router-dom";
import { useQuery } from "@tanstack/react-query";
import { listIdentities, type Card, type TaskDependency } from "@/lib/api";
import { Badge } from "@/components/ui/Badge";
import { Button } from "@/components/ui/Button";
import { EmptyState } from "@/components/ui/EmptyState";
import { Input } from "@/components/ui/Input";
import { Select } from "@/components/ui/Select";
import { formatDate, formatNumber, formatPercent } from "@/lib/format";
import {
  GRAPH_NODE_HEIGHT,
  GRAPH_NODE_WIDTH,
  blockedChainHighlight,
  buildDependencyGraph,
  findCycleHighlight,
  graphEdgeLabel,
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
import {
  contentToMinimap,
  minimapBox,
  viewForMinimapPoint,
  viewportRect,
} from "./dependencyMinimap";
import {
  applyGraphFilters,
  emptyGraphFilters,
  graphFiltersActive,
  readGraphFilters,
  writeGraphFilters,
  type GraphFilters,
} from "./dependencyGraphFilters";
import {
  graphSnapshotUrl,
  readGraphSnapshot,
} from "./dependencySnapshot";
import {
  addGraphReply,
  annotationAuthors,
  deleteGraphReply,
  updateGraphReply,
  annotationsFor,
  createGraphReply,
  setGraphAnnotationResolved,
  visibleAnnotationThreads,
  createGraphAnnotation,
  emptyAnnotationFilters,
  filterAnnotations,
  deleteGraphAnnotation,
  loadGraphAnnotations,
  persistGraphAnnotations,
  updateGraphAnnotation,
  type AnnotationFilters,
  type GraphAnnotation,
} from "./dependencyAnnotations";
import {
  buildGraphSVG,
  downloadBlob,
  exportDimensions,
  svgToPngBlob,
} from "./dependencyExport";
import { NoteText } from "./NoteText";
import { GraphNoteThread } from "./GraphNoteThread";
import { activeMentionQuery, completeMention, type MentionTarget } from "./noteLinks";
import {
  loadGraphPresets,
  makeGraphPreset,
  persistGraphPresets,
  presetState,
  removeGraphPreset,
  upsertGraphPreset,
  type GraphPreset,
} from "./dependencyPresets";

export interface DependencyGraphViewProps {
  /** Cards after the board filters have been applied. */
  cards: Card[];
  dependencies?: TaskDependency[];
  onOpenCard?: (cardId: string) => void;
  filtersActive?: boolean;
  onClearFilters?: () => void;
  /** Board id scopes the saved focus/expansion presets. */
  boardId?: string;
  /** Display name for an assignee id in the graph filter. */
  assigneeName?: (id: string) => string;
  /** Author recorded on new graph notes. */
  authorId?: string;
  authorName?: string;
}

interface ViewTransform {
  x: number;
  y: number;
  scale: number;
}

const HOME_VIEW: ViewTransform = { x: 32, y: 32, scale: 1 };
/** How far a pressed pointer may tremble, in pixels, before it drags. */
const DRAG_THRESHOLD = 4;
const PAN_STEP = 60;
/** Arrow keys move the view, so the drawing moves the other way. */
const PAN_KEYS: Record<string, { x: number; y: number }> = {
  ArrowLeft: { x: PAN_STEP, y: 0 },
  ArrowRight: { x: -PAN_STEP, y: 0 },
  ArrowUp: { x: 0, y: PAN_STEP },
  ArrowDown: { x: 0, y: -PAN_STEP },
};

/** The smallest shift that puts `start..start + size` inside `0..space`. */
function shiftIntoView(start: number, size: number, space: number): number {
  const margin = 16;
  if (start < margin || size + 2 * margin > space) return margin - start;
  return Math.min(0, space - margin - (start + size));
}

const MIN_SCALE = 0.25;
const MAX_SCALE = 2.5;
// Theme-aware inks (defined for both themes in index.css); each pair is at
// least 3:1 against its theme's page background.
export const EDGE_COLORS = {
  blocks: "var(--graph-edge-blocks)",
  depends_on: "var(--graph-edge-depends)",
  cycle: "var(--graph-edge-cycle)",
  chain: "var(--graph-edge-chain)",
} as const;

/**
 * Dash pattern per edge meaning. In forced-colors mode every stroke is painted
 * with the same system colour, so the pattern is what keeps blocks,
 * depends-on, blocked-chain and cycle edges distinguishable.
 */
export function edgeDashPattern(
  typeKey: string,
  state: { cyclic?: boolean; chained?: boolean } = {},
): string | undefined {
  if (state.cyclic) return "2 2";
  if (state.chained) return "8 3";
  if (typeKey === "depends_on") return "6 3";
  return undefined;
}

/** Node outlines; every value must stay at least 3:1 on the paper background. */
export const GRAPH_NODE_STROKES = {
  selected: "var(--graph-node-selected)",
  cyclic: "var(--graph-node-cyclic)",
  chained: "var(--graph-node-chained)",
  blocked: "var(--graph-node-blocked)",
  default: "var(--graph-node-default)",
} as const;

export interface GraphLegendItem {
  label: string;
  color: string;
  dim?: boolean;
}

/** Legend entries share the render constants so the swatches cannot drift. */
export const GRAPH_LEGEND: { nodes: GraphLegendItem[]; edges: GraphLegendItem[] } = {
  nodes: [
    { label: "selected", color: GRAPH_NODE_STROKES.selected },
    { label: "blocked", color: GRAPH_NODE_STROKES.blocked },
    { label: "cycle", color: GRAPH_NODE_STROKES.cyclic },
    { label: "filtered out", color: GRAPH_NODE_STROKES.default, dim: true },
  ],
  edges: [
    { label: "blocks", color: EDGE_COLORS.blocks },
    { label: "depends on", color: EDGE_COLORS.depends_on },
    { label: "cycle", color: EDGE_COLORS.cycle },
    { label: "blocked chain", color: EDGE_COLORS.chain },
  ],
};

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
  boardId = "",
  assigneeName = (id) => id,
  authorId = "",
  authorName = "",
}: DependencyGraphViewProps) {
  const graph = useMemo(() => buildDependencyGraph(cards, dependencies), [cards, dependencies]);
  const [searchParams, setSearchParams] = useSearchParams();
  const filters = useMemo(() => readGraphFilters(searchParams), [searchParams]);
  const setFilters = (next: GraphFilters) => {
    setSearchParams(writeGraphFilters(searchParams, next), { replace: true });
  };
  // A shared snapshot link restores these on mount; later edits stay local.
  const [initialSnapshot] = useState(() => readGraphSnapshot(searchParams));
  const [selectedId, setSelectedId] = useState<string | null>(initialSnapshot.selectedId);
  const [focusRootId, setFocusRootId] = useState<string | null>(initialSnapshot.focusRootId);
  const [expansions, setExpansions] = useState<ExpansionMap>(initialSnapshot.expansions);
  const [depth, setDepth] = useState(initialSnapshot.depth);
  const [annotations, setAnnotations] = useState<GraphAnnotation[]>(() =>
    searchParams.has("graph_notes") ? initialSnapshot.annotations : loadGraphAnnotations(boardId),
  );
  const [showAnnotations, setShowAnnotations] = useState(initialSnapshot.showAnnotations);
  const [selectedEdgeId, setSelectedEdgeId] = useState<string | null>(null);
  const [noteDraft, setNoteDraft] = useState("");
  const [editingNoteId, setEditingNoteId] = useState<string | null>(null);
  const [editingNoteText, setEditingNoteText] = useState("");
  const [noteFilters, setNoteFilters] = useState<AnnotationFilters>(emptyAnnotationFilters());
  const identitiesQuery = useQuery({
    queryKey: ["identities", "graph-mentions"],
    queryFn: ({ signal }) => listIdentities({ limit: 500 }, signal),
  });
  useEffect(() => {
    setAnnotations(loadGraphAnnotations(boardId));
    setSelectedEdgeId(null);
  }, [boardId]);
  const changeAnnotations = (next: GraphAnnotation[]) => {
    setAnnotations(next);
    persistGraphAnnotations(boardId, next);
  };
  const addNote = (targetType: "node" | "edge", targetId: string) => {
    if (!noteDraft.trim()) return;
    changeAnnotations([
      ...annotations,
      createGraphAnnotation(boardId, targetType, targetId, noteDraft, undefined, undefined, authorId, authorName),
    ]);
    setNoteDraft("");
  };
  const saveNote = () => {
    if (!editingNoteId) return;
    changeAnnotations(updateGraphAnnotation(annotations, editingNoteId, editingNoteText));
    setEditingNoteId(null);
    setEditingNoteText("");
  };
  const [presets, setPresets] = useState<GraphPreset[]>(() => loadGraphPresets(boardId));
  const [presetName, setPresetName] = useState("");
  const [activePresetId, setActivePresetId] = useState("");
  useEffect(() => {
    setPresets(loadGraphPresets(boardId));
    setActivePresetId("");
  }, [boardId]);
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
  const filterResult = useMemo(() => applyGraphFilters(shownGraph, filters), [shownGraph, filters]);
  const displayGraph = filterResult.graph;
  const layout = useMemo(() => layoutDependencyGraph(displayGraph), [displayGraph]);
  const cycles = useMemo(() => findCycleHighlight(displayGraph), [displayGraph]);
  const chain = useMemo(() => blockedChainHighlight(displayGraph, selectedId), [displayGraph, selectedId]);
  const stateOptions = useMemo(
    () => Array.from(new Set(graph.nodes.map((node) => node.stateKey))).sort(),
    [graph],
  );
  const priorityOptions = useMemo(
    () => Array.from(new Set(graph.nodes.map((node) => node.priority).filter(Boolean))).sort(),
    [graph],
  );
  const assigneeOptions = useMemo(
    () => Array.from(new Set(graph.nodes.flatMap((node) => node.assigneeIds))).sort(),
    [graph],
  );
  const breadcrumb = useMemo(
    () => breadcrumbPath(graph, focusRootId, selectedId, visible.nodeIds),
    [graph, focusRootId, selectedId, visible.nodeIds],
  );
  const selectedNode = selectedId ? graph.nodes.find((node) => node.id === selectedId) : undefined;
  const selectedEdge = selectedEdgeId ? graph.edges.find((edge) => edge.id === selectedEdgeId) : undefined;
  const annotationTarget = selectedEdge
    ? { type: "edge" as const, id: selectedEdge.id }
    : selectedId
      ? { type: "node" as const, id: selectedId }
      : null;
  const targetAnnotations = annotationTarget
    ? visibleAnnotationThreads(
        annotationsFor(annotations, annotationTarget.type, annotationTarget.id),
        noteFilters.includeResolved,
      )
    : [];
  const filteredNotes = useMemo(() => filterAnnotations(annotations, noteFilters), [annotations, noteFilters]);
  const noteAuthors = useMemo(() => annotationAuthors(annotations), [annotations]);
  const mentionByUsername = useMemo(() => {
    const map = new Map<string, MentionTarget>();
    for (const identity of identitiesQuery.data ?? []) {
      if (!identity.username) continue;
      map.set(identity.username.toLowerCase(), {
        id: identity.id,
        username: identity.username,
        displayName: identity.display_name || identity.username,
      });
    }
    return map;
  }, [identitiesQuery.data]);
  const mentionOf = (username: string) => mentionByUsername.get(username.toLowerCase());
  const cardByNumber = useMemo(() => new Map(graph.nodes.map((node) => [node.number, node])), [graph]);
  const cardOf = (number: number) => {
    const node = cardByNumber.get(number);
    return node ? { id: node.id, number: node.number, title: node.title } : undefined;
  };
  const mentionQuery = activeMentionQuery(noteDraft);
  const mentionOptions = useMemo(() => {
    if (mentionQuery === null) return [];
    const query = mentionQuery.toLowerCase();
    return (identitiesQuery.data ?? [])
      .filter((identity) => identity.username)
      .filter(
        (identity) =>
          identity.username!.toLowerCase().startsWith(query) ||
          (identity.display_name ?? "").toLowerCase().includes(query),
      )
      .slice(0, 6);
  }, [identitiesQuery.data, mentionQuery]);
  const navigateCard = (target: { id: string }) => {
    setSelectedEdgeId(null);
    setSelectedId(target.id);
    if (!shownGraph.nodes.some((node) => node.id === target.id)) {
      setFocusRootId(target.id);
      setFilters(emptyGraphFilters());
    }
    setTimeout(() => document.querySelector<SVGGElement>(`[data-node-id="${target.id}"]`)?.focus(), 0);
  };
  const navigateMention = (target: MentionTarget) => {
    setFilters({ ...filters, assigneeId: target.id });
  };
  const noteTargetLabel = (note: GraphAnnotation): string => {
    if (note.targetType === "node") {
      const node = graph.nodes.find((entry) => entry.id === note.targetId);
      return node ? `#${node.number}` : note.targetId.slice(0, 8);
    }
    const edge = graph.edges.find((entry) => entry.id === note.targetId);
    const from = edge ? graph.nodes.find((node) => node.id === edge.from) : undefined;
    const to = edge ? graph.nodes.find((node) => node.id === edge.to) : undefined;
    return from && to ? `#${from.number} → #${to.number}` : note.targetId;
  };
  const jumpToNote = (note: GraphAnnotation) => {
    if (note.targetType === "node") {
      setSelectedEdgeId(null);
      setSelectedId(note.targetId);
      if (!shownGraph.nodes.some((node) => node.id === note.targetId)) {
        setFocusRootId(note.targetId);
        setFilters(emptyGraphFilters());
      }
      setTimeout(() => document.querySelector<SVGGElement>(`[data-node-id="${note.targetId}"]`)?.focus(), 0);
      return;
    }
    const edge = graph.edges.find((entry) => entry.id === note.targetId);
    setSelectedEdgeId(note.targetId);
    if (edge) setSelectedId(edge.from);
    if (!shownGraph.edges.some((entry) => entry.id === note.targetId)) {
      setFocusRootId(edge?.from ?? null);
      setFilters(emptyGraphFilters());
    }
    setTimeout(() => document.querySelector<SVGGElement>(`[data-edge-id="${note.targetId}"]`)?.focus(), 0);
  };
  const targetLabel = selectedEdge
    ? `#${graph.nodes.find((node) => node.id === selectedEdge.from)?.number ?? "?"} → #${graph.nodes.find((node) => node.id === selectedEdge.to)?.number ?? "?"}`
    : selectedNode
      ? `#${selectedNode.number} ${selectedNode.title}`
      : "";
  const noteChips = useMemo(() => {
    if (!showAnnotations) return [];
    const nodeById = new Map(layout.nodes.map((node) => [node.id, node]));
    const edgeById = new Map(layout.edges.map((edge) => [edge.id, edge]));
    const slots = new Map<string, number>();
    return annotations.flatMap((note) => {
      const slotKey = `${note.targetType}:${note.targetId}`;
      const slot = slots.get(slotKey) ?? 0;
      slots.set(slotKey, slot + 1);
      let x = 0;
      let y = 0;
      if (note.targetType === "node") {
        const node = nodeById.get(note.targetId);
        if (!node) return [];
        x = node.x + 8;
        y = node.y + GRAPH_NODE_HEIGHT + 6 + slot * 16;
      } else {
        const edge = edgeById.get(note.targetId);
        const from = edge ? nodeById.get(edge.from) : undefined;
        const to = edge ? nodeById.get(edge.to) : undefined;
        if (!from || !to) return [];
        x = (from.x + GRAPH_NODE_WIDTH + to.x) / 2;
        y = (from.y + to.y) / 2 + GRAPH_NODE_HEIGHT / 2 + slot * 16;
      }
      const text = note.text.length > 30 ? `${note.text.slice(0, 29)}…` : note.text;
      return [{ id: note.id, x, y, text, targetType: note.targetType }];
    });
  }, [annotations, layout, showAnnotations]);
  const [view, setView] = useState<ViewTransform>(initialSnapshot.view);
  const drag = useRef<{
    pointerId: number;
    x: number;
    y: number;
    startX: number;
    startY: number;
    moved: boolean;
  } | null>(null);
  /** The last press was a drag; the click that can follow it is not one. */
  const dragged = useRef(false);
  const pressFocus = useRef(false);
  const viewportRef = useRef<HTMLDivElement | null>(null);
  const hintId = useId();
  const [viewportSize, setViewportSize] = useState({ width: 800, height: 420 });
  const minimapDrag = useRef(false);
  useEffect(() => {
    const element = viewportRef.current;
    if (!element) return;
    const update = () => setViewportSize({ width: element.clientWidth || 800, height: element.clientHeight || 420 });
    update();
    if (typeof ResizeObserver === "undefined") return;
    const observer = new ResizeObserver(update);
    observer.observe(element);
    return () => observer.disconnect();
  }, []);
  const minimapWidth = 180;
  const minimapHeight = 110;
  const minimap = useMemo(
    () => minimapBox(Math.max(1, layout.width), Math.max(1, layout.height), minimapWidth, minimapHeight),
    [layout.width, layout.height],
  );
  const minimapViewport = useMemo(
    () => viewportRect(view, viewportSize.width, viewportSize.height, minimap),
    [view, viewportSize, minimap],
  );
  const navigateMinimap = (event: ReactPointerEvent<SVGSVGElement>) => {
    const rect = event.currentTarget.getBoundingClientRect();
    const next = viewForMinimapPoint(
      event.clientX - rect.left,
      event.clientY - rect.top,
      view.scale,
      viewportSize.width,
      viewportSize.height,
      minimap,
    );
    setView((current) => ({ ...current, ...next }));
  };
  const savePreset = () => {
    const name = presetName.trim();
    if (!name) return;
    const id = `preset-${Date.now()}-${Math.random().toString(36).slice(2, 8)}`;
    const preset = makeGraphPreset(id, name, { selectedId, depth, focusRootId, expansions, filters });
    const next = upsertGraphPreset(presets, preset);
    setPresets(next);
    persistGraphPresets(boardId, next);
    setPresetName("");
    setActivePresetId(id);
  };
  const applyPreset = (id: string) => {
    const preset = presets.find((entry) => entry.id === id);
    if (!preset) {
      setActivePresetId("");
      return;
    }
    const state = presetState(preset);
    setSelectedId(state.selectedId);
    setDepth(state.depth);
    setFocusRootId(state.focusRootId);
    setExpansions(state.expansions);
    setFilters(state.filters);
    setActivePresetId(id);
  };
  const deletePreset = () => {
    const next = removeGraphPreset(presets, activePresetId);
    setPresets(next);
    persistGraphPresets(boardId, next);
    setActivePresetId("");
  };

  const [snapshotUrl, setSnapshotUrl] = useState("");
  const [copyNote, setCopyNote] = useState("");
  const focusLabel = focusRootId
    ? `#${graph.nodes.find((node) => node.id === focusRootId)?.number ?? focusRootId.slice(0, 8)}`
    : "";
  const exportSVG = () =>
    buildGraphSVG({ layout, cycles, chain, selectedId, filterResult, filters, focusLabel, annotations, showAnnotations });
  const downloadSVG = () => {
    downloadBlob(
      new Blob([exportSVG()], { type: "image/svg+xml;charset=utf-8" }),
      `dependency-graph-${boardId || "board"}.svg`,
    );
  };
  const downloadPNG = async () => {
    const svg = exportSVG();
    const { width, height } = exportDimensions(layout);
    try {
      const png = await svgToPngBlob(svg, width, height);
      downloadBlob(png, `dependency-graph-${boardId || "board"}.png`);
    } catch (error) {
      setCopyNote(error instanceof Error ? error.message : "Could not export the PNG");
    }
  };
  const copySnapshot = async () => {
    const url = graphSnapshotUrl(window.location.href, {
      selectedId, depth, focusRootId, expansions, filters, view, annotations, showAnnotations,
    });
    setSnapshotUrl(url);
    try {
      await navigator.clipboard.writeText(url);
      setCopyNote("Snapshot link copied");
    } catch {
      setCopyNote("Copy the snapshot link below");
    }
  };

  const zoom = (factor: number) => {
    setView((current) => ({ ...current, scale: clampScale(current.scale * factor) }));
  };

  const handleGraphKey = (event: ReactKeyboardEvent) => {
    if (event.ctrlKey || event.metaKey || event.altKey) return;
    const pan = PAN_KEYS[event.key];
    if (pan) setView((current) => ({ ...current, x: current.x + pan.x, y: current.y + pan.y }));
    else if (event.key === "+" || event.key === "=") zoom(1.25);
    else if (event.key === "-") zoom(0.8);
    else if (event.key === "0") setView(HOME_VIEW);
    else return;
    event.preventDefault();
  };

  // Tab reaches cards and links outside the canvas. A press must not move them
  // away from under the pointer. A press gives focus at `mousedown`, which a
  // tap sends only after the pointer is up.
  const showBox = (left: number, top: number, boxWidth: number, boxHeight: number) => {
    if (drag.current || pressFocus.current) return;
    const width = viewportRef.current?.clientWidth || viewportSize.width;
    const height = viewportRef.current?.clientHeight || viewportSize.height;
    setView((current) => ({
      ...current,
      x: current.x + shiftIntoView(current.x + left * current.scale, boxWidth * current.scale, width),
      y: current.y + shiftIntoView(current.y + top * current.scale, boxHeight * current.scale, height),
    }));
  };
  const showEdge = (edge: { from: string; to: string }) => {
    const from = layout.nodes.find((node) => node.id === edge.from);
    const to = layout.nodes.find((node) => node.id === edge.to);
    if (!from || !to) return;
    const [x1, x2] = [from.x + GRAPH_NODE_WIDTH, to.x];
    const [y1, y2] = [from.y + GRAPH_NODE_HEIGHT / 2, to.y + GRAPH_NODE_HEIGHT / 2];
    showBox(Math.min(x1, x2), Math.min(y1, y2), Math.abs(x2 - x1), Math.abs(y2 - y1));
  };
  const cardCount = shownGraph.nodes.length;
  const linkCount = shownGraph.edges.length;
  const graphSummary = `Task dependency graph, ${formatNumber(cardCount)} card${cardCount === 1 ? "" : "s"}, ${formatNumber(linkCount)} link${linkCount === 1 ? "" : "s"}`;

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
        <Badge variant="indigo">{formatNumber(shownGraph.nodes.length)} cards</Badge>
        <Badge variant="slate">{formatNumber(shownGraph.edges.length)} dependency links</Badge>
        {cycles.nodeIds.size > 0 ? <Badge variant="red">{formatNumber(cycles.nodeIds.size)} in cycles</Badge> : null}
        {selectedId && chain.nodeIds.size > 1 ? (
          <Badge variant="amber">{formatNumber(chain.nodeIds.size - 1)} upstream blockers</Badge>
        ) : null}
        {focusRootId ? <Badge variant="purple">{formatNumber(visible.hidden)} hidden by focus</Badge> : null}
        <div className="ml-auto flex items-center gap-1">
          <Button size="sm" variant="outline" aria-label="Zoom out" onClick={() => zoom(0.8)}>
            −
          </Button>
          <span className="w-12 text-center font-mono text-[11px] text-slate-400">
            {formatPercent(Math.round(view.scale * 100))}
          </span>
          <Button size="sm" variant="outline" aria-label="Zoom in" onClick={() => zoom(1.25)}>
            +
          </Button>
          <Button size="sm" variant="ghost" onClick={() => setView(HOME_VIEW)}>
            Reset
          </Button>
          <Button size="sm" variant="outline" onClick={downloadSVG}>
            SVG
          </Button>
          <Button size="sm" variant="outline" onClick={() => void downloadPNG()}>
            PNG
          </Button>
          <Button size="sm" variant="outline" onClick={() => void copySnapshot()}>
            Share
          </Button>
        </div>
      </div>

      {snapshotUrl ? (
        <div className="flex flex-wrap items-center gap-2">
          <Input
            readOnly
            value={snapshotUrl}
            aria-label="Snapshot link"
            className="min-w-0 flex-1 font-mono text-[11px]"
            onFocus={(event) => event.currentTarget.select()}
          />
          {copyNote ? <span className="text-[11px] text-slate-400">{copyNote}</span> : null}
        </div>
      ) : null}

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
                    {formatNumber(value)} hop{value === 1 ? "" : "s"}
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

      <div className="flex flex-wrap items-center gap-2 rounded-md border border-slate-800 px-2 py-1.5">
        <Select
          aria-label="Graph state filter"
          value={filters.stateKey}
          onChange={(event) => setFilters({ ...filters, stateKey: event.target.value })}
          className="w-36"
        >
          <option value="">All states</option>
          {stateOptions.map((value) => (
            <option key={value} value={value}>
              {value}
            </option>
          ))}
        </Select>
        <Select
          aria-label="Graph assignee filter"
          value={filters.assigneeId}
          onChange={(event) => setFilters({ ...filters, assigneeId: event.target.value })}
          className="w-40"
        >
          <option value="">All assignees</option>
          {assigneeOptions.map((value) => (
            <option key={value} value={value}>
              {assigneeName(value)}
            </option>
          ))}
        </Select>
        <Select
          aria-label="Graph priority filter"
          value={filters.priority}
          onChange={(event) => setFilters({ ...filters, priority: event.target.value })}
          className="w-32"
        >
          <option value="">All priorities</option>
          {priorityOptions.map((value) => (
            <option key={value} value={value}>
              {value}
            </option>
          ))}
        </Select>
        <Select
          aria-label="Graph edge type filter"
          value={filters.edgeType}
          onChange={(event) => setFilters({ ...filters, edgeType: event.target.value })}
          className="w-36"
        >
          <option value="">All edge types</option>
          <option value="blocks">blocks</option>
          <option value="depends_on">depends on</option>
        </Select>
        <Select
          aria-label="Graph filter display mode"
          value={filters.mode}
          onChange={(event) => setFilters({ ...filters, mode: event.target.value === "hide" ? "hide" : "dim" })}
          className="w-36"
        >
          <option value="dim">Dim unrelated</option>
          <option value="hide">Hide unrelated</option>
        </Select>
        <Button
          size="sm"
          variant="ghost"
          disabled={!graphFiltersActive(filters)}
          onClick={() => setFilters(emptyGraphFilters())}
        >
          Clear graph filters
        </Button>
        <span className="ml-auto text-[11px] text-slate-500">
          {formatNumber(filterResult.matchedNodeIds.size)} of {formatNumber(shownGraph.nodes.length)} match
        </span>
      </div>

      {boardId ? (
        <div className="flex flex-wrap items-center gap-2">
          <Input
            value={presetName}
            onChange={(event) => setPresetName(event.target.value)}
            placeholder="Focus preset name…"
            aria-label="Focus preset name"
            className="w-48"
          />
          <Button size="sm" variant="outline" disabled={!presetName.trim()} onClick={savePreset}>
            Save preset
          </Button>
          <Select
            aria-label="Saved focus presets"
            value={activePresetId}
            onChange={(event) => applyPreset(event.target.value)}
            className="w-48"
          >
            <option value="">Saved presets…</option>
            {presets.map((preset) => (
              <option key={preset.id} value={preset.id}>
                {preset.name}
              </option>
            ))}
          </Select>
          {activePresetId ? (
            <Button size="sm" variant="ghost" onClick={deletePreset}>
              Delete preset
            </Button>
          ) : null}
          <span className="text-[11px] text-slate-500">Restores the selected card, depth and expansions.</span>
        </div>
      ) : null}

      <div className="flex flex-wrap items-center gap-2 rounded-md border border-slate-800 px-2 py-1.5">
        <span className="text-xs text-slate-400">
          {annotationTarget ? `Notes on ${targetLabel}` : "Select a card or edge to annotate"}
        </span>
        <Input
          value={noteDraft}
          onChange={(event) => setNoteDraft(event.target.value)}
          placeholder="Short note…"
          aria-label="New graph note"
          disabled={!annotationTarget}
          className="w-56"
        />
        <Button
          size="sm"
          variant="outline"
          disabled={!annotationTarget || !noteDraft.trim()}
          onClick={() => annotationTarget && addNote(annotationTarget.type, annotationTarget.id)}
        >
          Add note
        </Button>
        <Button size="sm" variant="ghost" onClick={() => setShowAnnotations((value) => !value)}>
          {showAnnotations ? "Hide notes" : "Show notes"}
        </Button>
      </div>

      {mentionQuery !== null && mentionOptions.length > 0 ? (
        <div role="listbox" aria-label="Mention suggestions" className="flex flex-wrap gap-1">
          {mentionOptions.map((identity) => (
            <button
              key={identity.id}
              type="button"
              role="option"
              aria-selected="false"
              onClick={() => setNoteDraft(completeMention(noteDraft, identity.username!))}
              className="rounded border border-indigo-800 bg-indigo-950/60 px-1.5 py-0.5 font-mono text-[10px] text-indigo-300 hover:border-indigo-600"
            >
              @{identity.username} <span className="font-sans text-indigo-400/80">{identity.display_name}</span>
            </button>
          ))}
        </div>
      ) : null}

      {targetAnnotations.length > 0 ? (
        <ul className="space-y-1">
          {targetAnnotations.map((note) => (
            <li key={note.id} className="flex flex-wrap items-center gap-2 rounded border border-slate-800 px-2 py-1 text-xs">
              {editingNoteId === note.id ? (
                <>
                  <Input
                    value={editingNoteText}
                    onChange={(event) => setEditingNoteText(event.target.value)}
                    aria-label="Edit graph note"
                    className="min-w-0 flex-1"
                  />
                  <Button size="sm" variant="primary" onClick={saveNote}>
                    Save
                  </Button>
                  <Button size="sm" variant="ghost" onClick={() => setEditingNoteId(null)}>
                    Cancel
                  </Button>
                </>
              ) : (
                <>
                  <NoteText
                    text={note.text}
                    mentionOf={mentionOf}
                    cardOf={cardOf}
                    onMention={navigateMention}
                    onCard={navigateCard}
                    className="min-w-0 flex-1 break-words text-slate-300"
                  />
                  <Button
                    size="sm"
                    variant="ghost"
                    onClick={() => {
                      setEditingNoteId(note.id);
                      setEditingNoteText(note.text);
                    }}
                  >
                    Edit
                  </Button>
                  <Button
                    size="sm"
                    variant="ghost"
                    onClick={() => changeAnnotations(deleteGraphAnnotation(annotations, note.id))}
                  >
                    Delete
                  </Button>
                </>
              )}
              <GraphNoteThread
                note={note}
                onReply={(text) =>
                  changeAnnotations(
                    addGraphReply(
                      annotations,
                      note.id,
                      createGraphReply(text, undefined, undefined, authorId, authorName),
                    ),
                  )
                }
                onEditReply={(replyId, text) =>
                  changeAnnotations(updateGraphReply(annotations, note.id, replyId, text))
                }
                onDeleteReply={(replyId) =>
                  changeAnnotations(deleteGraphReply(annotations, note.id, replyId))
                }
                onToggleResolved={() =>
                  changeAnnotations(setGraphAnnotationResolved(annotations, note.id, !note.resolved))
                }
                renderText={(text) => (
                  <NoteText
                    text={text}
                    mentionOf={mentionOf}
                    cardOf={cardOf}
                    onMention={navigateMention}
                    onCard={navigateCard}
                  />
                )}
              />
            </li>
          ))}
        </ul>
      ) : null}

      <div className="space-y-2 rounded-md border border-slate-800 px-2 py-1.5">
        <div className="flex flex-wrap items-center gap-2">
          <Input
            value={noteFilters.search}
            onChange={(event) => setNoteFilters({ ...noteFilters, search: event.target.value })}
            placeholder="Search notes…"
            aria-label="Search graph notes"
            className="w-48"
          />
          <Select
            aria-label="Filter notes by author"
            value={noteFilters.authorId}
            onChange={(event) => setNoteFilters({ ...noteFilters, authorId: event.target.value })}
            className="w-40"
          >
            <option value="">All authors</option>
            {noteAuthors.map((author) => (
              <option key={author.id} value={author.id}>
                {author.name}
              </option>
            ))}
          </Select>
          <Input
            type="date"
            value={noteFilters.since}
            onChange={(event) => setNoteFilters({ ...noteFilters, since: event.target.value })}
            aria-label="Notes created since"
            className="w-40"
          />
          <Select
            aria-label="Filter notes by target type"
            value={noteFilters.targetType}
            onChange={(event) =>
              setNoteFilters({ ...noteFilters, targetType: event.target.value as AnnotationFilters["targetType"] })
            }
            className="w-36"
          >
            <option value="">Nodes and edges</option>
            <option value="node">Nodes only</option>
            <option value="edge">Edges only</option>
          </Select>
          <label className="flex items-center gap-1 text-[11px] text-slate-400">
            <input
              type="checkbox"
              checked={noteFilters.includeResolved}
              onChange={(event) => setNoteFilters({ ...noteFilters, includeResolved: event.target.checked })}
            />
            Show resolved
          </label>
          <Button size="sm" variant="ghost" onClick={() => setNoteFilters(emptyAnnotationFilters())}>
            Clear
          </Button>
          <span className="ml-auto text-[11px] text-slate-500">
            {formatNumber(filteredNotes.length)} of {formatNumber(annotations.length)}
          </span>
        </div>
        {annotations.length === 0 ? (
          <p className="text-xs text-slate-500">No notes yet.</p>
        ) : filteredNotes.length === 0 ? (
          <p className="text-xs text-slate-500">No notes match these filters.</p>
        ) : (
          <ul className="max-h-40 space-y-1 overflow-y-auto">
            {filteredNotes.map((note) => (
              <li key={note.id} className="flex flex-wrap items-center gap-2 rounded border border-slate-800 px-2 py-1 text-xs">
                <NoteText
                  text={note.text}
                  mentionOf={mentionOf}
                  cardOf={cardOf}
                  onMention={navigateMention}
                  onCard={navigateCard}
                  className="min-w-0 flex-1 truncate text-slate-300"
                />
                <Badge variant="slate">{noteTargetLabel(note)}</Badge>
                {note.resolved ? (
                  <Badge variant="green" className="normal-case">
                    resolved
                  </Badge>
                ) : null}
                {note.replies.length > 0 ? (
                  <span className="text-[10px] text-slate-500">
                    {formatNumber(note.replies.length)} {note.replies.length === 1 ? "reply" : "replies"}
                  </span>
                ) : null}
                <span className="text-[10px] text-slate-500">
                  {note.authorName || note.authorId || "unknown"} · {formatDate(note.createdAt)}
                </span>
                <Button size="sm" variant="outline" onClick={() => jumpToNote(note)}>
                  Jump
                </Button>
              </li>
            ))}
          </ul>
        )}
      </div>

      {visible.capped ? (
        <p className="rounded border border-amber-900/60 bg-amber-950/30 px-3 py-2 text-xs text-amber-200">
          Showing {formatNumber(shownGraph.nodes.length)} of {formatNumber(graph.totalNodes)} cards (the graph is capped). Use the board filters or
          collapse expansions to narrow it.
        </p>
      ) : null}

      {filterResult.empty && graphFiltersActive(filters) ? (
        <div className="flex flex-1 items-center justify-center">
          <EmptyState
            title="No cards match these graph filters"
            description="Clear a graph filter or widen the focus to bring cards back."
            action={
              <Button variant="secondary" onClick={() => setFilters(emptyGraphFilters())}>
                Clear graph filters
              </Button>
            }
          />
        </div>
      ) : displayGraph.edges.length === 0 ? (
        <div className="flex flex-1 items-center justify-center">
          <EmptyState
            title={graphFiltersActive(filters) ? "No links among matching cards" : "No dependencies yet"}
            description={
              graphFiltersActive(filters)
                ? "The matching cards have no dependency edges left after filtering."
                : "Link cards with blocks or depends_on from the task drawer to draw the graph."
            }
            action={
              graphFiltersActive(filters) ? (
                <Button variant="secondary" onClick={() => setFilters(emptyGraphFilters())}>
                  Clear graph filters
                </Button>
              ) : undefined
            }
          />
        </div>
      ) : (
        <div
          ref={viewportRef}
          role="group"
          tabIndex={0}
          aria-label="Dependency graph canvas"
          aria-describedby={hintId}
          onKeyDown={handleGraphKey}
          className="relative min-h-[420px] flex-1 cursor-grab touch-pinch-zoom select-none overflow-hidden rounded-md border border-slate-800 bg-slate-950 active:cursor-grabbing"
          onPointerDown={(event) => {
            if (event.button !== 0) return;
            drag.current = {
              pointerId: event.pointerId,
              x: event.clientX,
              y: event.clientY,
              startX: view.x,
              startY: view.y,
              moved: false,
            };
            dragged.current = false;
          }}
          onMouseDown={() => {
            pressFocus.current = true;
            setTimeout(() => {
              pressFocus.current = false;
            }, 0);
          }}
          onClickCapture={(event) => {
            // `detail` is 0 for a click that no pointer made.
            if (dragged.current && event.detail > 0) event.stopPropagation();
            dragged.current = false;
          }}
          onPointerMove={(event) => {
            const current = drag.current;
            if (!current || current.pointerId !== event.pointerId) return;
            if (!current.moved) {
              if (event.buttons === 0) {
                // Released outside the canvas, before it had the pointer.
                drag.current = null;
                return;
              }
              if (Math.hypot(event.clientX - current.x, event.clientY - current.y) < DRAG_THRESHOLD) return;
              // Not on press: the click would then go to the canvas instead of
              // the card or link under the pointer.
              event.currentTarget.setPointerCapture(event.pointerId);
              current.moved = true;
              dragged.current = true;
            }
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
          {/* Not role="img": the cards and links in it are controls. */}
          <svg className="h-full w-full" role="group" aria-label={graphSummary}>
            <defs>
              {marker("dep-arrow-blocks", EDGE_COLORS.blocks)}
              {marker("dep-arrow-depends", EDGE_COLORS.depends_on)}
              {marker("dep-arrow-cycle", EDGE_COLORS.cycle)}
              {marker("dep-arrow-chain", EDGE_COLORS.chain)}
            </defs>
            <g transform={`translate(${view.x} ${view.y}) scale(${view.scale})`}>
              {layout.edges.map((edge) => {
                const cyclic = cycles.edgeIds.has(edge.id);
                const chained = chain.edgeIds.has(edge.id);
                const typeColor = edge.typeKey === "depends_on" ? EDGE_COLORS.depends_on : EDGE_COLORS.blocks;
                const stroke = cyclic ? EDGE_COLORS.cycle : chained ? EDGE_COLORS.chain : typeColor;
                const arrow = cyclic ? "cycle" : chained ? "chain" : edge.typeKey === "depends_on" ? "depends" : "blocks";
                return (
                  <g
                    key={edge.id}
                    opacity={filterResult.dimmedEdgeIds.has(edge.id) ? 0.15 : 1}
                    data-edge-id={edge.id}
                    role="button"
                    aria-label={graphEdgeLabel(edge, displayGraph.nodes)}
                    tabIndex={0}
                    className="group cursor-pointer outline-none focus-visible:opacity-100"
                    onFocus={() => showEdge(edge)}
                    onClick={(event) => {
                      event.stopPropagation();
                      setSelectedEdgeId(edge.id);
                    }}
                    onKeyDown={(event) => {
                      if (event.key !== "Enter" && event.key !== " ") return;
                      event.preventDefault();
                      setSelectedEdgeId(edge.id);
                    }}
                  >
                    {/* Also widens the area that takes a click. */}
                    <path
                      data-focus-ring
                      d={edge.path}
                      fill="none"
                      stroke={GRAPH_NODE_STROKES.selected}
                      strokeWidth={9}
                      className="opacity-0 group-focus-visible:opacity-100"
                    />
                    <path
                      d={edge.path}
                      fill="none"
                      stroke={stroke}
                      strokeDasharray={edgeDashPattern(edge.typeKey, { cyclic, chained })}
                      strokeWidth={edge.id === selectedEdgeId ? 4 : cyclic || chained ? 2.5 : 1.5}
                      markerEnd={`url(#dep-arrow-${arrow})`}
                    />
                  </g>
                );
              })}
              {layout.nodes.map((node) => {
                const cyclic = cycles.nodeIds.has(node.id);
                const chained = chain.nodeIds.has(node.id);
                const selected = node.id === selectedId;
                const stroke = selected ? GRAPH_NODE_STROKES.selected : cyclic ? GRAPH_NODE_STROKES.cyclic : chained ? GRAPH_NODE_STROKES.chained : node.blocked ? GRAPH_NODE_STROKES.blocked : GRAPH_NODE_STROKES.default;
                const fill = selected ? "#1e1b4b" : cyclic ? "#450a0a" : chained ? "#451a03" : node.blocked ? "#422006" : "#0f172a";
                return (
                  <g
                    key={node.id}
                    data-node-id={node.id}
                    transform={`translate(${node.x} ${node.y})`}
                    role="button"
                    tabIndex={0}
                    aria-label={graphNodeLabel(node)}
                    opacity={filterResult.dimmedNodeIds.has(node.id) ? 0.25 : 1}
                    className="group cursor-pointer outline-none focus-visible:opacity-100"
                    onFocus={() => showBox(node.x, node.y, GRAPH_NODE_WIDTH, GRAPH_NODE_HEIGHT)}
                    onClick={() => {
                      setSelectedEdgeId(null);
                      setSelectedId(node.id);
                      onOpenCard?.(node.id);
                    }}
                    onKeyDown={(event) => {
                      if (event.key !== "Enter" && event.key !== " ") return;
                      event.preventDefault();
                      setSelectedEdgeId(null);
                      setSelectedId(node.id);
                      onOpenCard?.(node.id);
                    }}
                  >
                    <rect
                      data-focus-ring
                      x={-5}
                      y={-5}
                      width={GRAPH_NODE_WIDTH + 10}
                      height={GRAPH_NODE_HEIGHT + 10}
                      rx={12}
                      fill="none"
                      stroke={GRAPH_NODE_STROKES.selected}
                      strokeWidth={3}
                      className="pointer-events-none opacity-0 group-focus-visible:opacity-100"
                    />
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
              {noteChips.map((chip) => {
                const width = Math.min(200, Math.max(48, chip.text.length * 5.5 + 10));
                return (
                  <g key={chip.id} transform={`translate(${chip.x} ${chip.y})`} opacity={0.95}>
                    <rect width={width} height={14} rx={3} fill="#1e293b" stroke={chip.targetType === "edge" ? "#22d3ee" : "#64748b"} />
                    <text x={5} y={10} fill="#cbd5e1" fontSize={9}>
                      {chip.text}
                    </text>
                  </g>
                );
              })}
            </g>
          </svg>
          <svg
            width={minimapWidth}
            height={minimapHeight}
            role="img"
            aria-label="Dependency graph minimap"
            className="absolute bottom-2 right-2 cursor-pointer rounded border border-slate-700 bg-slate-900/90 shadow-lg"
            onPointerDown={(event) => {
              event.stopPropagation();
              minimapDrag.current = true;
              event.currentTarget.setPointerCapture(event.pointerId);
              navigateMinimap(event);
            }}
            onPointerMove={(event) => {
              if (!minimapDrag.current) return;
              event.stopPropagation();
              navigateMinimap(event);
            }}
            onPointerUp={(event) => {
              minimapDrag.current = false;
              event.stopPropagation();
            }}
            onPointerCancel={() => {
              minimapDrag.current = false;
            }}
          >
            <rect width={minimapWidth} height={minimapHeight} fill="transparent" />
            {layout.nodes.map((node) => {
              const point = contentToMinimap(node.x, node.y, minimap);
              return (
                <rect
                  key={node.id}
                  x={point.x}
                  y={point.y}
                  width={Math.max(1, GRAPH_NODE_WIDTH * minimap.scale)}
                  height={Math.max(1, GRAPH_NODE_HEIGHT * minimap.scale)}
                  rx={1}
                  fill={node.id === selectedId ? "#818cf8" : node.blocked ? "#d97706" : "#475569"}
                />
              );
            })}
            <rect
              x={minimapViewport.x}
              y={minimapViewport.y}
              width={minimapViewport.width}
              height={minimapViewport.height}
              fill="rgba(129,140,248,0.18)"
              stroke="#818cf8"
              strokeWidth={1}
            />
          </svg>
        </div>
      )}

      <div className="flex flex-wrap items-center gap-x-4 gap-y-1 text-[11px] text-slate-500">
        <span className="font-semibold uppercase tracking-wide text-slate-600">Nodes</span>
        {GRAPH_LEGEND.nodes.map((item) => (
          <span key={item.label} className="flex items-center gap-1">
            <span
              className="h-2.5 w-2.5 rounded-sm border-2"
              style={{ borderColor: item.color, opacity: item.dim ? 0.3 : 1 }}
            />
            {item.label}
          </span>
        ))}
        <span className="ml-2 font-semibold uppercase tracking-wide text-slate-600">Edges</span>
        {GRAPH_LEGEND.edges.map((item) => (
          <span key={item.label} className="flex items-center gap-1">
            <span className="h-0.5 w-4" style={{ backgroundColor: item.color }} />
            {item.label}
          </span>
        ))}
        <span id={hintId} className="ml-auto">
          Click a card or press Enter to open it · drag or arrow keys pan · wheel or + and − zoom · 0 resets
        </span>
      </div>
    </div>
  );
}
