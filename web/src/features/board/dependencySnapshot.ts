import type { ExpansionMap } from "./dependencyExploration";
import { sanitizeAnnotations, type GraphAnnotation } from "./dependencyAnnotations";
import { normalizeDepth } from "./dependencyPresets";
import { readGraphFilters, writeGraphFilters, type GraphFilters } from "./dependencyGraphFilters";

export interface GraphViewTransform {
  x: number;
  y: number;
  scale: number;
}

export interface GraphSnapshotState {
  selectedId: string | null;
  depth: number;
  focusRootId: string | null;
  expansions: ExpansionMap;
  filters: GraphFilters;
  view: GraphViewTransform;
  annotations: GraphAnnotation[];
  showAnnotations: boolean;
}

export const DEFAULT_GRAPH_VIEW: GraphViewTransform = { x: 32, y: 32, scale: 1 };
export const MIN_GRAPH_VIEW_SCALE = 0.25;
export const MAX_GRAPH_VIEW_SCALE = 2.5;
export const GRAPH_SNAPSHOT_PARAM_KEYS = [
  "graph_selected",
  "graph_focus",
  "graph_depth",
  "graph_expand",
  "graph_view",
  "graph_notes",
  "graph_notes_hidden",
] as const;

function encodeJSON(value: unknown): string {
  return btoa(JSON.stringify(value)).replace(/\+/g, "-").replace(/\//g, "_").replace(/=+$/, "");
}

function decodeJSON(raw: string | null): unknown {
  if (!raw) return undefined;
  try {
    const padded = raw.replace(/-/g, "+").replace(/_/g, "/").padEnd(Math.ceil(raw.length / 4) * 4, "=");
    return JSON.parse(atob(padded));
  } catch {
    return undefined;
  }
}

function sanitizeExpansions(value: unknown): ExpansionMap {
  if (!value || typeof value !== "object" || Array.isArray(value)) return {};
  const out: ExpansionMap = {};
  for (const [id, entry] of Object.entries(value as Record<string, unknown>)) {
    if (!entry || typeof entry !== "object") continue;
    const raw = entry as Record<string, unknown>;
    const next: ExpansionMap[string] = {};
    if (raw.upstream === true) next.upstream = true;
    if (raw.downstream === true) next.downstream = true;
    if (next.upstream || next.downstream) out[id] = next;
  }
  return out;
}

export function encodeExpansions(expansions: ExpansionMap): string {
  return Object.keys(expansions).length === 0 ? "" : encodeJSON(expansions);
}

export function decodeExpansions(raw: string | null): ExpansionMap {
  return sanitizeExpansions(decodeJSON(raw));
}

export function encodeView(view: GraphViewTransform): string {
  const round = (value: number) => Math.round(value * 1000) / 1000;
  return `${round(view.x)},${round(view.y)},${round(view.scale)}`;
}

export function decodeView(raw: string | null): GraphViewTransform {
  if (!raw) return { ...DEFAULT_GRAPH_VIEW };
  const [x, y, scale] = raw.split(",").map(Number);
  if (![x, y, scale].every(Number.isFinite) || scale <= 0) return { ...DEFAULT_GRAPH_VIEW };
  // A shared link is untrusted input; keep it inside the zoom range the view supports.
  return { x, y, scale: Math.min(MAX_GRAPH_VIEW_SCALE, Math.max(MIN_GRAPH_VIEW_SCALE, scale)) };
}

export function readGraphSnapshot(params: URLSearchParams): GraphSnapshotState {
  return {
    selectedId: params.get("graph_selected") || null,
    depth: normalizeDepth(params.get("graph_depth")),
    focusRootId: params.get("graph_focus") || null,
    expansions: decodeExpansions(params.get("graph_expand")),
    filters: readGraphFilters(params),
    view: decodeView(params.get("graph_view")),
    annotations: sanitizeAnnotations(decodeJSON(params.get("graph_notes"))),
    showAnnotations: params.get("graph_notes_hidden") !== "1",
  };
}

/** Writes the whole graph view state, preserving the board's own params. */
export function writeGraphSnapshot(params: URLSearchParams, state: GraphSnapshotState): URLSearchParams {
  const next = writeGraphFilters(params, state.filters);
  const setOrDelete = (key: string, value: string) => {
    if (value) next.set(key, value);
    else next.delete(key);
  };
  setOrDelete("graph_selected", state.selectedId ?? "");
  setOrDelete("graph_focus", state.focusRootId ?? "");
  setOrDelete("graph_depth", state.depth === 2 ? "" : String(normalizeDepth(state.depth)));
  setOrDelete("graph_expand", encodeExpansions(state.expansions));
  const view = encodeView(state.view);
  setOrDelete("graph_view", view === encodeView(DEFAULT_GRAPH_VIEW) ? "" : view);
  setOrDelete("graph_notes", state.annotations.length === 0 ? "" : encodeJSON(state.annotations));
  setOrDelete("graph_notes_hidden", state.showAnnotations ? "" : "1");
  return next;
}

export function graphSnapshotUrl(href: string, state: GraphSnapshotState): string {
  const url = new URL(href);
  url.search = writeGraphSnapshot(url.searchParams, state).toString();
  return url.toString();
}
