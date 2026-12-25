import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act, fireEvent, render, screen } from "@testing-library/react";
import { createMemoryRouter, RouterProvider } from "react-router-dom";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

const live = vi.hoisted(() => ({ emit: (_event: unknown) => {} }));
vi.mock("@/features/task/TaskDrawer", () => ({ default: () => null }));
vi.mock("../CyclePanel", () => ({ CyclePanel: () => null }));
vi.mock("@/lib/ws", () => ({
  wsClient: {
    subscribe: () => {},
    onEvent: (handler: (event: unknown) => void) => {
      live.emit = handler;
      return () => {};
    },
  },
}));
vi.mock("@/lib/api", async (importOriginal) => {
  const empty = async () => [];
  return {
    ...(await importOriginal<typeof import("@/lib/api")>()),
    getBoardSnapshotConditional: vi.fn(),
    getBoardSnapshot: vi.fn(),
    listTaskTypes: vi.fn(empty),
    listComponents: vi.fn(empty),
    listReleaseVersions: vi.fn(empty),
    listMilestones: vi.fn(empty),
    listIdentitiesByIds: vi.fn(empty),
    listViews: vi.fn(async () => [
      { id: "v1", name: "Bugs", config: { version: 1, filters: { typeKeys: ["bug"] } }, sharing: "private", owner_id: "u1" },
    ]),
  };
});

import { ApiError, type BoardCardFilterParams, type BoardSnapshot, getBoardSnapshot, getBoardSnapshotConditional } from "@/lib/api";
import BoardPage from "../BoardPage";
import { FILTER_SEARCH_DELAY_MS } from "../useBoardFilterSearch";

function snapshot(titles: string[], counts: Partial<BoardSnapshot> & { inColumn?: number }): BoardSnapshot {
  const { inColumn, ...rest } = counts;
  const cards = titles.map((title, i) => ({ id: title, number: 5000 - i, title, type_key: "task", state_key: "ready", version: 1 }));
  return {
    definition: { id: "b1", name: "Big board", task_types: [] },
    columns: [
      { column: { key: "ready", label: "Ready", state_keys: ["ready"], position: 0 }, cards, card_count: inColumn ?? titles.length, wip_usage: 900, wip_limit: null, over_limit: false },
    ],
    total: titles.length,
    limit: 1000,
    truncated: false,
    ...rest,
  } as unknown as BoardSnapshot;
}

interface Request {
  filters?: BoardCardFilterParams;
  signal: AbortSignal;
  answer: (value: BoardSnapshot | Error) => Promise<void>;
}
let requests: Request[] = [];
const tick = (ms = 0) => act(async () => void (await vi.advanceTimersByTimeAsync(ms)));
const settle = () => tick(FILTER_SEARCH_DELAY_MS);

async function openBoard(board: BoardSnapshot, query = "") {
  vi.mocked(getBoardSnapshotConditional).mockResolvedValue({ snapshot: board, etag: null, notModified: false });
  const router = createMemoryRouter([{ path: "/workspaces/:workspaceId/boards/:boardId", element: <BoardPage /> }], {
    initialEntries: [`/workspaces/w1/boards/b1?presentation=list${query}`],
  });
  render(
    <QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}>
      <RouterProvider router={router} />
    </QueryClientProvider>,
  );
  await tick(50);
}

const large = () => snapshot(["new login", "new other"], { truncated: true, total: 1240, inColumn: 1240 });
const box = () => screen.getByRole("searchbox") as HTMLInputElement;
const type = (text: string) => fireEvent.change(box(), { target: { value: text } });
const shows = (text: string | RegExp) => screen.queryAllByText(text).length > 0;

describe("board filters", () => {
  beforeEach(() => {
    vi.useFakeTimers();
    window.localStorage.clear();
    requests = [];
    vi.mocked(getBoardSnapshot).mockImplementation(
      (_board, signal, filters) =>
        new Promise((resolve, reject) => {
          requests.push({
            filters,
            signal: signal!,
            answer: async (value) => {
              if (value instanceof Error) reject(value);
              else resolve(value);
              await tick();
            },
          });
        }),
    );
  });
  afterEach(() => vi.useRealTimers());

  it("never asks the server on a fully loaded board", async () => {
    await openBoard(snapshot(["new login", "new other"], {}));
    type("login");
    await tick(150);
    expect(shows("new login")).toBe(true);
    expect(shows("new other")).toBe(false);
    await tick(2000);
    expect(requests).toHaveLength(0);
  });

  it("finds older cards once typing pauses and keeps the focus", async () => {
    await openBoard(large());
    expect(shows(/newest 1,000 of 1,240 cards/)).toBe(true);
    box().focus();
    type("lo");
    await tick(100);
    type("login");
    await tick(200);
    expect(requests).toHaveLength(0);
    // Until the answer arrives, the loaded cards that match are shown.
    expect(shows("Searching all 1,240 cards…")).toBe(true);
    expect(shows("new login")).toBe(true);
    expect(shows("new other")).toBe(false);
    await settle();
    expect(requests.map((request) => request.filters)).toEqual([{ q: "login" }]);
    await requests[0].answer(snapshot(["new login", "old login"], {}));
    expect(shows("old login")).toBe(true);
    expect(shows(/^2 of 1,240 cards match\. WIP/)).toBe(true);
    expect(document.activeElement).toBe(box());
  });

  it("drops an outdated answer and keeps the last one meanwhile", async () => {
    await openBoard(large());
    type("a");
    await settle();
    await requests[0].answer(snapshot(["answer a"], {}));
    type("ab");
    await settle();
    expect(shows("answer a")).toBe(true);
    expect(shows("Searching all 1,240 cards…")).toBe(true);
    type("abc");
    await settle();
    expect(requests[1].signal.aborted).toBe(true);
    await requests[2].answer(snapshot(["answer abc"], {}));
    await requests[1].answer(snapshot(["answer ab"], {}));
    expect(shows("answer abc")).toBe(true);
    expect(shows("answer ab")).toBe(false);
  });

  it("returns to the loaded cards at once when the filter is cleared", async () => {
    await openBoard(large());
    type("login");
    await settle();
    await requests[0].answer(snapshot(["old login"], {}));
    type("");
    await tick(150);
    expect(shows("new other")).toBe(true);
    expect(shows("old login")).toBe(false);
    expect(shows(/newest 1,000 of 1,240 cards/)).toBe(true);
  });

  it("says when more cards match than fit", async () => {
    await openBoard(large(), "&type=bug");
    await requests[0].answer(snapshot(["one"], { truncated: true, total: 1100, inColumn: 1100 }));
    expect(shows(/^1,100 of 1,240 cards match\. Showing the newest 1,000\./)).toBe(true);
  });

  it.each([
    ["shared link", "&type=bug&assignee=__unassigned__&assignee=u2&cancelled=active&milestone=m1&component=c1&fix_version=f1", { type: ["bug"], assignee: ["u2"], unassigned: true, cancelled: false, milestone: ["m1"], component_id: ["c1"], fix_version_id: ["f1"] }],
    ["saved view", "&view=v1", { type: ["bug"] }],
  ])("searches for the filters of a %s", async (_name, query, filters) => {
    await openBoard(large(), query);
    await settle();
    expect(requests.map((request) => request.filters)).toEqual([filters]);
  });

  it.each(["task.updated", "hierarchy.node.moved"])("refreshes the found cards on %s", async (type) => {
    await openBoard(large(), "&q=login");
    await requests[0].answer(snapshot(["old login"], {}));
    act(() => live.emit({ type }));
    await tick(250);
    expect(shows("old login")).toBe(true);
    await requests[1].answer(snapshot(["old login renamed"], {}));
    expect(shows("old login renamed")).toBe(true);
  });

  it("does not claim there are no matches while searching", async () => {
    await openBoard(large(), "&q=ancient");
    expect(shows("Searching older cards…")).toBe(true);
    expect(shows("No cards match these filters")).toBe(false);
    await requests[0].answer(snapshot([], {}));
    expect(shows("No cards match these filters")).toBe(true);
    expect(shows(/^0 of 1,240 cards match/)).toBe(true);
  });

  it("reports a failed search, keeps loaded matches and retries", async () => {
    await openBoard(large(), "&q=login");
    await requests[0].answer(new ApiError("database is busy", "internal", 500));
    expect(shows(/Could not search all 1,240 cards \(database is busy\)\. Showing matches among the newest 1,000 only\./)).toBe(true);
    expect(shows("new login")).toBe(true);
    const retry = screen.getByRole("button", { name: "Retry" });
    retry.focus();
    fireEvent.click(retry);
    await tick();
    expect(document.activeElement).not.toBe(document.body);
    await requests[1].answer(snapshot(["old login"], {}));
    expect(shows("old login")).toBe(true);
    expect(screen.queryByRole("button", { name: "Retry" })).toBeNull();
  });

  it("filters a loaded board by milestone and component", async () => {
    const board = snapshot(["in release", "in part", "neither"], {});
    Object.assign(board.columns[0].cards[0], { milestone_id: "m1" });
    Object.assign(board.columns[0].cards[1], { component_ids: ["c1"] });
    await openBoard(board, "&milestone=m1");
    expect(shows("in release")).toBe(true);
    expect(shows("in part")).toBe(false);
  });
});
