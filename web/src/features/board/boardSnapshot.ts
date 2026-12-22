import type { QueryClient } from "@tanstack/react-query";
import {
  BoardSnapshot,
  getBoardSnapshot,
  getBoardSnapshotConditional,
} from "@/lib/api";
import { snapshotKey } from "./useRescheduleCard";

/** Where the last ETag for a board's snapshot is kept. */
export const snapshotEtagKey = (boardId: string) => ["board-snapshot-etag", boardId];

/**
 * Loads a board snapshot with a conditional GET.
 *
 * The ETag from the previous response is sent as If-None-Match. On 304 the
 * server sends no body, so the data already in the query cache is reused (and
 * any optimistic update made since the last fetch is preserved). A changed
 * board returns 200 with a new ETag, which websocket-driven invalidations then
 * pick up like any other refetch.
 */
export async function fetchBoardSnapshot(
  client: QueryClient,
  boardId: string,
  signal?: AbortSignal,
): Promise<BoardSnapshot> {
  const etag = client.getQueryData<string>(snapshotEtagKey(boardId));
  const result = await getBoardSnapshotConditional(boardId, etag, signal);
  if (result.notModified) {
    const cached = client.getQueryData<BoardSnapshot>(snapshotKey(boardId));
    if (cached) return cached;
    // Nothing cached to reuse: fetch the body even though the tag matched.
    return getBoardSnapshot(boardId, signal);
  }
  if (result.etag) {
    client.setQueryData(snapshotEtagKey(boardId), result.etag);
  } else {
    client.removeQueries({ queryKey: snapshotEtagKey(boardId), exact: true });
  }
  return result.snapshot as BoardSnapshot;
}
