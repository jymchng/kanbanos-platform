import type { QueryClient } from "@tanstack/react-query";
import {
  BoardSnapshot,
  getBoardSnapshot,
  getBoardSnapshotConditional,
} from "@/lib/api";
import { snapshotKey } from "./useRescheduleCard";

/** Where the last ETag for a board's snapshot is kept. */
export const snapshotEtagKey = (boardId: string) => ["board-snapshot-etag", boardId];

interface InflightSnapshot {
  promise: Promise<BoardSnapshot>;
  /** Generation the request was started in; a newer generation makes it stale. */
  epoch: number;
}

/** One in-flight snapshot request per board, shared by concurrent callers. */
const inflight = new Map<string, InflightSnapshot>();
/** Bumped on invalidation so a request started before a websocket update is not reused. */
const epochs = new Map<string, number>();

const epochFor = (boardId: string) => epochs.get(boardId) ?? 0;

/**
 * Marks a board's snapshot stale. Any in-flight request for it is detached:
 * callers arriving after this point start a fresh request instead of joining
 * the old one, and the old response will not write its ETag into the cache.
 */
export function invalidateBoardSnapshot(boardId: string): void {
  epochs.set(boardId, epochFor(boardId) + 1);
  inflight.delete(boardId);
}

async function loadBoardSnapshot(
  client: QueryClient,
  boardId: string,
  epoch: number,
  signal?: AbortSignal,
): Promise<BoardSnapshot> {
  const etag = client.getQueryData<string>(snapshotEtagKey(boardId));
  const result = await getBoardSnapshotConditional(boardId, etag, signal);
  // A websocket update arrived while this request was in flight: its body (or
  // its 304) may predate the change, so fetch fresh instead of trusting it.
  const stale = epoch !== epochFor(boardId);
  if (result.notModified) {
    if (!stale) {
      const cached = client.getQueryData<BoardSnapshot>(snapshotKey(boardId));
      if (cached) return cached;
    }
    // Nothing cached to reuse, or the cache was invalidated mid-flight.
    return getBoardSnapshot(boardId, signal);
  }
  if (stale) {
    return getBoardSnapshot(boardId, signal);
  }
  if (result.etag) {
    client.setQueryData(snapshotEtagKey(boardId), result.etag);
  } else {
    client.removeQueries({ queryKey: snapshotEtagKey(boardId), exact: true });
  }
  return result.snapshot as BoardSnapshot;
}

/**
 * Loads a board snapshot with a conditional GET, coalescing identical
 * concurrent requests for the same board into one network call.
 *
 * The ETag from the previous response is sent as If-None-Match. On 304 the
 * server sends no body, so the data already in the query cache is reused (and
 * any optimistic update made since the last fetch is preserved). A changed
 * board returns 200 with a new ETag, which websocket-driven invalidations then
 * pick up like any other refetch.
 *
 * A caller-supplied abort signal is never shared: aborting it would cancel the
 * request for every coalesced caller, so that request bypasses the in-flight
 * map and stays private to the caller.
 */
export function fetchBoardSnapshot(
  client: QueryClient,
  boardId: string,
  signal?: AbortSignal,
): Promise<BoardSnapshot> {
  const epoch = epochFor(boardId);
  if (signal) return loadBoardSnapshot(client, boardId, epoch, signal);

  const existing = inflight.get(boardId);
  if (existing && existing.epoch === epoch) return existing.promise;

  const promise = loadBoardSnapshot(client, boardId, epoch).finally(() => {
    // Only clear our own entry; an invalidation may already have replaced it.
    if (inflight.get(boardId)?.promise === promise) inflight.delete(boardId);
  });
  inflight.set(boardId, { promise, epoch });
  return promise;
}
