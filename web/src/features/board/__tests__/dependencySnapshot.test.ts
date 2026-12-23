import { describe, expect, it } from "vitest";
import {
  DEFAULT_GRAPH_VIEW,
  decodeView,
  graphSnapshotUrl,
  readGraphSnapshot,
  writeGraphSnapshot,
  type GraphSnapshotState,
} from "../dependencySnapshot";

const state: GraphSnapshotState = {
  selectedId: "9f8e7d6c-0000-4000-8000-000000000001",
  depth: 3,
  focusRootId: "9f8e7d6c-0000-4000-8000-000000000002",
  expansions: {
    "9f8e7d6c-0000-4000-8000-000000000001": { downstream: true },
    "9f8e7d6c-0000-4000-8000-000000000002": { upstream: true, downstream: true },
  },
  filters: {
    stateKey: "backlog",
    assigneeId: "a1",
    priority: "high",
    edgeType: "blocks",
    mode: "hide",
  },
  view: { x: -10.1234, y: 20, scale: 1.5 },
  annotations: [
    {
      id: "n1",
      boardId: "board-1",
      targetType: "node",
      targetId: "9f8e7d6c-0000-4000-8000-000000000001",
      text: "waiting on the API",
      authorId: "u1",
      authorName: "Ada",
      createdAt: "2026-01-02T03:04:05Z",
      updatedAt: "2026-01-02T03:04:05Z",
    resolved: false,
    resolvedAt: "",
    replies: [],
    },
  ],
  showAnnotations: false,
};

describe("dependencySnapshot", () => {
  it("round-trips the full graph view state through URL params", () => {
    const params = writeGraphSnapshot(new URLSearchParams("view=v1&type=bug"), state);
    expect(params.get("view")).toBe("v1");
    expect(params.get("type")).toBe("bug");
    const restored = readGraphSnapshot(params);
    expect(restored).toEqual({ ...state, view: { x: -10.123, y: 20, scale: 1.5 } });
  });

  it("keeps default state out of the URL", () => {
    const params = writeGraphSnapshot(new URLSearchParams(), {
      selectedId: null,
      depth: 2,
      focusRootId: null,
      expansions: {},
      filters: { stateKey: "", assigneeId: "", priority: "", edgeType: "", mode: "dim" },
      view: DEFAULT_GRAPH_VIEW,
      annotations: [],
      showAnnotations: true,
    });
    expect(params.toString()).toBe("");
    expect(readGraphSnapshot(params)).toEqual({
      selectedId: null,
      depth: 2,
      focusRootId: null,
      expansions: {},
      filters: { stateKey: "", assigneeId: "", priority: "", edgeType: "", mode: "dim" },
      view: DEFAULT_GRAPH_VIEW,
      annotations: [],
      showAnnotations: true,
    });
  });

  it("falls back on malformed expansion and view values", () => {
    const params = new URLSearchParams("graph_expand=not-base64&graph_view=nope");
    const restored = readGraphSnapshot(params);
    expect(restored.expansions).toEqual({});
    expect(restored.view).toEqual(DEFAULT_GRAPH_VIEW);
  });

  it("clamps restored zoom to the supported range", () => {
    expect(decodeView("0,0,100").scale).toBe(2.5);
    expect(decodeView("0,0,0.01").scale).toBe(0.25);
    expect(decodeView("10,20,1.5")).toEqual({ x: 10, y: 20, scale: 1.5 });
  });

  it("builds an absolute snapshot URL", () => {
    const url = graphSnapshotUrl("https://kanbanos.example/boards/b1?presentation=graph#top", state);
    const parsed = new URL(url);
    expect(parsed.pathname).toBe("/boards/b1");
    expect(parsed.searchParams.get("presentation")).toBe("graph");
    expect(parsed.searchParams.get("graph_focus")).toBe(state.focusRootId);
    expect(parsed.hash).toBe("#top");
  });
});
