import { useMemo } from "react";
import { useQuery } from "@tanstack/react-query";
import { BoardCardFilterParams, BoardSnapshot, getBoardSnapshot } from "@/lib/api";
import { useDebouncedValue } from "@/lib/useDebouncedValue";
import { BoardFilters, UNASSIGNED } from "./boardFilters";
import { snapshotKey } from "./useRescheduleCard";

/** How long the filters must rest before the server is asked. */
export const FILTER_SEARCH_DELAY_MS = 300;

/** The board filters as snapshot query parameters; empty when none is active. */
export function boardFilterParams(filters: BoardFilters): BoardCardFilterParams {
  const params: BoardCardFilterParams = {};
  const text = filters.text.trim();
  if (text) params.q = text;
  const assignees = filters.assigneeIds.filter((id) => id !== UNASSIGNED);
  for (const [key, values] of [
    ["type", filters.typeKeys],
    ["priority", filters.priorities],
    ["assignee", assignees],
    ["tag", filters.tags],
    ["component_id", filters.componentIds],
    ["fix_version_id", filters.fixVersionIds],
    ["milestone", filters.milestoneIds ?? []],
  ] as const) {
    if (values.length > 0) params[key] = [...values];
  }
  if (assignees.length < filters.assigneeIds.length) params.unassigned = true;
  if (filters.cancelled !== "any") params.cancelled = filters.cancelled === "only";
  return params;
}

export interface BoardFilterSearch {
  /** Filters are active on a board this browser holds only partly. */
  active: boolean;
  /** The matching cards of the whole board; kept while a newer answer loads. */
  answer?: BoardSnapshot;
  /** The answer to the current filters is still on its way. */
  searching: boolean;
  error: unknown;
  retry: () => void;
}

/**
 * Searches all cards of a truncated board on the server. A fully loaded board
 * is filtered in the browser and never sends a request.
 *
 * The query key extends the board's snapshot key, so whatever refreshes or
 * patches the snapshot (live updates, moves, edits) reaches the answer too.
 */
export function useBoardFilterSearch(boardId: string, filters: BoardFilters, truncated: boolean): BoardFilterSearch {
  const wanted = useMemo(() => JSON.stringify(boardFilterParams(filters)), [filters]);
  const settled = useDebouncedValue(wanted, FILTER_SEARCH_DELAY_MS);
  const active = truncated && wanted !== "{}";
  const enabled = active && settled !== "{}";
  const query = useQuery({
    queryKey: [...snapshotKey(boardId), "filtered", settled],
    queryFn: ({ signal }) => getBoardSnapshot(boardId, signal, JSON.parse(settled) as BoardCardFilterParams),
    enabled,
    placeholderData: (previous, previousQuery) => (previousQuery?.queryKey[1] === boardId ? previous : undefined),
  });
  const waiting = wanted !== settled;
  const error = enabled && !waiting && !query.isFetching ? query.error : null;
  return {
    active,
    answer: enabled ? query.data : undefined,
    searching: active && !error && (waiting || query.isPlaceholderData || query.data === undefined),
    error,
    retry: () => void query.refetch(),
  };
}
