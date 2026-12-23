import type { ExpansionMap } from "./dependencyExploration";
import { normalizeGraphFilters, type GraphFilters } from "./dependencyGraphFilters";

export const GRAPH_PRESET_VERSION = 1 as const;
export const DEFAULT_EXPLORATION_DEPTH = 2;
export const MAX_GRAPH_PRESETS = 20;

export interface GraphPresetState {
  selectedId: string | null;
  depth: number;
  focusRootId: string | null;
  expansions: ExpansionMap;
  filters: GraphFilters;
}

export interface GraphPreset extends GraphPresetState {
  id: string;
  name: string;
  createdAt: string;
  version: typeof GRAPH_PRESET_VERSION;
}

type PresetStorage = Pick<Storage, "getItem" | "setItem">;

export function presetStorageKey(boardId: string): string {
  return `kanbanos:graph-presets:${boardId}`;
}

export function normalizeDepth(value: unknown): number {
  const n = typeof value === "number" ? Math.trunc(value) : Number(value);
  if (!Number.isFinite(n) || n < 1) return DEFAULT_EXPLORATION_DEPTH;
  return Math.min(99, n);
}

function sanitizeExpansions(value: unknown): ExpansionMap {
  if (!value || typeof value !== "object" || Array.isArray(value)) return {};
  const out: ExpansionMap = {};
  for (const [nodeId, entry] of Object.entries(value as Record<string, unknown>)) {
    if (!nodeId || !entry || typeof entry !== "object") continue;
    const raw = entry as Record<string, unknown>;
    const next: ExpansionMap[string] = {};
    if (raw.upstream === true) next.upstream = true;
    if (raw.downstream === true) next.downstream = true;
    if (next.upstream || next.downstream) out[nodeId] = next;
  }
  return out;
}

function stringOrNull(value: unknown): string | null {
  return typeof value === "string" && value !== "" ? value : null;
}

/** Exact, cloned state to apply back to the graph view. */
export function presetState(preset: GraphPreset): GraphPresetState {
  return {
    selectedId: preset.selectedId,
    depth: normalizeDepth(preset.depth),
    focusRootId: preset.focusRootId,
    expansions: sanitizeExpansions(preset.expansions),
    filters: normalizeGraphFilters(preset.filters),
  };
}

export function makeGraphPreset(
  id: string,
  name: string,
  state: GraphPresetState,
  createdAt = new Date().toISOString(),
): GraphPreset {
  return {
    id,
    name: name.trim(),
    createdAt,
    version: GRAPH_PRESET_VERSION,
    selectedId: state.selectedId,
    depth: normalizeDepth(state.depth),
    focusRootId: state.focusRootId,
    expansions: sanitizeExpansions(state.expansions),
    filters: normalizeGraphFilters(state.filters),
  };
}

export function parseGraphPresets(raw: string | null): GraphPreset[] {
  if (!raw) return [];
  let parsed: unknown;
  try {
    parsed = JSON.parse(raw);
  } catch {
    return [];
  }
  if (!Array.isArray(parsed)) return [];
  const out: GraphPreset[] = [];
  for (const entry of parsed) {
    if (!entry || typeof entry !== "object") continue;
    const value = entry as Record<string, unknown>;
    if (value.version !== GRAPH_PRESET_VERSION) continue;
    if (typeof value.id !== "string" || !value.id || typeof value.name !== "string" || !value.name) continue;
    out.push({
      id: value.id,
      name: value.name,
      createdAt: typeof value.createdAt === "string" ? value.createdAt : "",
      version: GRAPH_PRESET_VERSION,
      selectedId: stringOrNull(value.selectedId),
      depth: normalizeDepth(value.depth),
      focusRootId: stringOrNull(value.focusRootId),
      expansions: sanitizeExpansions(value.expansions),
      filters: normalizeGraphFilters(
        value.filters && typeof value.filters === "object" ? (value.filters as Partial<GraphFilters>) : null,
      ),
    });
  }
  return out;
}

export function serializeGraphPresets(presets: GraphPreset[]): string {
  return JSON.stringify(presets);
}

/** Replace a preset with the same id, otherwise append it. */
export function upsertGraphPreset(presets: GraphPreset[], preset: GraphPreset): GraphPreset[] {
  const index = presets.findIndex((entry) => entry.id === preset.id);
  if (index === -1) {
    const next = [...presets, preset];
    // Keep the newest presets; without this localStorage could grow forever.
    return next.length > MAX_GRAPH_PRESETS ? next.slice(next.length - MAX_GRAPH_PRESETS) : next;
  }
  const next = [...presets];
  next[index] = preset;
  return next;
}

export function removeGraphPreset(presets: GraphPreset[], id: string): GraphPreset[] {
  return presets.filter((preset) => preset.id !== id);
}

export function loadGraphPresets(boardId: string, storage?: PresetStorage): GraphPreset[] {
  const target = storage ?? (typeof localStorage === "undefined" ? undefined : localStorage);
  if (!boardId || !target) return [];
  try {
    return parseGraphPresets(target.getItem(presetStorageKey(boardId)));
  } catch {
    // Storage can be blocked (privacy mode, disabled cookies): no presets.
    return [];
  }
}

export function persistGraphPresets(boardId: string, presets: GraphPreset[], storage?: PresetStorage): void {
  const target = storage ?? (typeof localStorage === "undefined" ? undefined : localStorage);
  if (!boardId || !target) return;
  try {
    target.setItem(presetStorageKey(boardId), serializeGraphPresets(presets));
  } catch {
    // Quota exceeded or storage blocked: the in-memory presets still work.
  }
}
