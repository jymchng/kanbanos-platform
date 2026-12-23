import { beforeEach, describe, expect, it } from "vitest";
import {
  loadGraphPresets,
  makeGraphPreset,
  MAX_GRAPH_PRESETS,
  parseGraphPresets,
  persistGraphPresets,
  presetState,
  removeGraphPreset,
  serializeGraphPresets,
  upsertGraphPreset,
} from "../dependencyPresets";

const state = {
  selectedId: "t2",
  depth: 3,
  focusRootId: "t1",
  expansions: {
    t1: { downstream: true },
    t2: { upstream: true, downstream: true },
  },
  filters: {
    stateKey: "backlog",
    assigneeId: "a1",
    priority: "high",
    edgeType: "blocks",
    mode: "hide" as const,
  },
};

describe("dependencyPresets", () => {
  beforeEach(() => localStorage.clear());

  it("round-trips a focus/expansion preset exactly", () => {
    const preset = makeGraphPreset("p1", "  Deep dive  ", state, "2026-01-02T03:04:05Z");
    expect(preset.name).toBe("Deep dive");

    const parsed = parseGraphPresets(serializeGraphPresets([preset]));
    expect(parsed).toEqual([preset]);
    expect(presetState(parsed[0])).toEqual(state);
  });

  it("keeps presets per board", () => {
    const preset = makeGraphPreset("p1", "Mine", state);
    persistGraphPresets("board-1", [preset]);
    persistGraphPresets("board-2", []);
    expect(loadGraphPresets("board-1")).toEqual([preset]);
    expect(loadGraphPresets("board-2")).toEqual([]);
    expect(loadGraphPresets("board-3")).toEqual([]);
  });

  it("upserts by id and removes", () => {
    const first = makeGraphPreset("p1", "First", state);
    const second = makeGraphPreset("p2", "Second", { ...state, depth: 1 });
    const renamed = makeGraphPreset("p1", "Renamed", { ...state, selectedId: null });
    let presets = upsertGraphPreset([], first);
    presets = upsertGraphPreset(presets, second);
    presets = upsertGraphPreset(presets, renamed);
    expect(presets.map((preset) => preset.name)).toEqual(["Renamed", "Second"]);
    expect(presets[0].selectedId).toBeNull();
    expect(removeGraphPreset(presets, "p1").map((preset) => preset.id)).toEqual(["p2"]);
  });

  it("caps saved presets and keeps the newest", () => {
    let presets = [makeGraphPreset("p0", "Preset 0", state)];
    for (let i = 1; i < MAX_GRAPH_PRESETS + 2; i += 1) {
      presets = upsertGraphPreset(presets, makeGraphPreset(`p${i}`, `Preset ${i}`, state));
    }
    expect(presets).toHaveLength(MAX_GRAPH_PRESETS);
    expect(presets[0].id).toBe("p2");
    expect(presets[presets.length - 1].id).toBe(`p${MAX_GRAPH_PRESETS + 1}`);
  });

  it("survives blocked or quota-exceeded storage", () => {
    const broken = {
      getItem: () => { throw new Error("blocked"); },
      setItem: () => { throw new Error("quota exceeded"); },
    };
    expect(loadGraphPresets("board-1", broken)).toEqual([]);
    expect(() => persistGraphPresets("board-1", [], broken)).not.toThrow();
  });

  it("normalizes depth and drops malformed stored data", () => {
    expect(makeGraphPreset("p1", "Zero", { ...state, depth: 0 }).depth).toBe(2);
    expect(makeGraphPreset("p2", "Huge", { ...state, depth: 1000 }).depth).toBe(99);
    expect(parseGraphPresets("not json")).toEqual([]);
    expect(parseGraphPresets(JSON.stringify([{ id: "x", name: "old", version: 0 }]))).toEqual([]);
  });
});
