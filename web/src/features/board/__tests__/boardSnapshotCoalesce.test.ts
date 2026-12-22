import { QueryClient } from "@tanstack/react-query";
import { beforeEach, describe, expect, it, vi } from "vitest";
import type { BoardSnapshot } from "@/lib/api";
import { getBoardSnapshot, getBoardSnapshotConditional } from "@/lib/api";
import { fetchBoardSnapshot, invalidateBoardSnapshot, snapshotEtagKey } from "../boardSnapshot";
import { snapshotKey } from "../useRescheduleCard";

vi.mock("@/lib/api", () => ({
  getBoardSnapshot: vi.fn(),
  getBoardSnapshotConditional: vi.fn(),
}));

const conditional = vi.mocked(getBoardSnapshotConditional);
const unconditional = vi.mocked(getBoardSnapshot);

function snapshot(total: number): BoardSnapshot {
  return { definition: { name: "Board" }, columns: [], total } as unknown as BoardSnapshot;
}

function deferred<T>() {
  let resolve!: (value: T) => void;
  let reject!: (reason?: unknown) => void;
  const promise = new Promise<T>((res, rej) => {
    resolve = res;
    reject = rej;
  });
  return { promise, resolve, reject };
}

let client: QueryClient;

beforeEach(() => {
  vi.clearAllMocks();
  invalidateBoardSnapshot("board-1");
  invalidateBoardSnapshot("board-2");
  client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
});

describe("fetchBoardSnapshot", () => {
  it("issues one network request for concurrent fetches of the same board", async () => {
    const request = deferred<{ snapshot: BoardSnapshot; etag: string | null; notModified: boolean }>();
    conditional.mockReturnValue(request.promise);

    const first = fetchBoardSnapshot(client, "board-1");
    const second = fetchBoardSnapshot(client, "board-1");

    expect(second).toBe(first);
    expect(conditional).toHaveBeenCalledTimes(1);

    request.resolve({ snapshot: snapshot(1), etag: '"v1"', notModified: false });
    await expect(first).resolves.toMatchObject({ total: 1 });
    await expect(second).resolves.toMatchObject({ total: 1 });
  });

  it("does not coalesce different boards", async () => {
    conditional.mockResolvedValue({ snapshot: snapshot(1), etag: null, notModified: false });

    await Promise.all([
      fetchBoardSnapshot(client, "board-1"),
      fetchBoardSnapshot(client, "board-2"),
    ]);

    expect(conditional).toHaveBeenCalledTimes(2);
    expect(conditional).toHaveBeenCalledWith("board-1", undefined, undefined);
    expect(conditional).toHaveBeenCalledWith("board-2", undefined, undefined);
  });

  it("stores the ETag and sends it with the next request", async () => {
    conditional.mockResolvedValueOnce({ snapshot: snapshot(1), etag: '"v1"', notModified: false });
    await fetchBoardSnapshot(client, "board-1");
    expect(client.getQueryData(snapshotEtagKey("board-1"))).toBe('"v1"');

    conditional.mockResolvedValueOnce({ snapshot: snapshot(1), etag: '"v1"', notModified: true });
    client.setQueryData(snapshotKey("board-1"), snapshot(1));
    await fetchBoardSnapshot(client, "board-1");

    expect(conditional).toHaveBeenLastCalledWith("board-1", '"v1"', undefined);
  });

  it("reuses cached data on 304 instead of fetching the body", async () => {
    const cached = snapshot(5);
    client.setQueryData(snapshotKey("board-1"), cached);
    client.setQueryData(snapshotEtagKey("board-1"), '"v5"');
    conditional.mockResolvedValue({ snapshot: null, etag: '"v5"', notModified: true });

    await expect(fetchBoardSnapshot(client, "board-1")).resolves.toBe(cached);
    expect(unconditional).not.toHaveBeenCalled();
  });

  it("starts a new request after an invalidation", async () => {
    conditional.mockResolvedValue({ snapshot: snapshot(1), etag: null, notModified: false });
    await fetchBoardSnapshot(client, "board-1");
    invalidateBoardSnapshot("board-1");
    await fetchBoardSnapshot(client, "board-1");

    expect(conditional).toHaveBeenCalledTimes(2);
  });

  it("does not reuse an in-flight request that predates a websocket invalidation", async () => {
    const stale = deferred<{ snapshot: BoardSnapshot; etag: string | null; notModified: boolean }>();
    conditional.mockReturnValueOnce(stale.promise);
    const first = fetchBoardSnapshot(client, "board-1");

    invalidateBoardSnapshot("board-1");

    conditional.mockResolvedValueOnce({ snapshot: snapshot(2), etag: '"v2"', notModified: false });
    const second = fetchBoardSnapshot(client, "board-1");

    expect(second).not.toBe(first);
    expect(conditional).toHaveBeenCalledTimes(2);

    stale.resolve({ snapshot: snapshot(1), etag: '"stale"', notModified: false });
    await Promise.all([first, second]);

    // The stale response must not overwrite the ETag for the fresh generation.
    expect(client.getQueryData(snapshotEtagKey("board-1"))).toBe('"v2"');
  });

  it("does not share a caller-owned abortable request", async () => {
    conditional.mockResolvedValue({ snapshot: snapshot(1), etag: null, notModified: false });
    const controller = new AbortController();

    await Promise.all([
      fetchBoardSnapshot(client, "board-1", controller.signal),
      fetchBoardSnapshot(client, "board-1"),
    ]);

    // The abortable call bypasses the in-flight map, so it cannot cancel the
    // shared request; the plain call still coalesces on its own.
    expect(conditional).toHaveBeenCalledTimes(2);
    expect(conditional).toHaveBeenCalledWith("board-1", undefined, controller.signal);
    expect(conditional).toHaveBeenCalledWith("board-1", undefined, undefined);
  });
});
