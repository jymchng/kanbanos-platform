import { useQuery } from "@tanstack/react-query";
import { listTasks, type Task } from "@/lib/api";
import { useDebouncedValue } from "@/lib/useDebouncedValue";

const SEARCH_PAUSE_MS = 200;
const MAX_CARDS = 8;
const NO_CARDS: Task[] = [];

/**
 * Looks cards of a workspace up by number or by the text a card shows. The
 * cards always belong to the text now typed: while an answer is under way
 * there are none.
 */
export function useCardSearch(workspaceId: string | null, text: string) {
  const typed = text.trim();
  const term = useDebouncedValue(typed, SEARCH_PAUSE_MS);
  const query = useQuery({
    queryKey: ["tasks", "find", workspaceId, term],
    queryFn: ({ signal }) =>
      listTasks({ workspace_id: workspaceId ?? undefined, find: term, limit: MAX_CARDS }, signal),
    enabled: Boolean(workspaceId) && term !== "",
    staleTime: 10_000,
  });
  const active = Boolean(workspaceId) && typed !== "";
  const current = active && typed === term;
  return {
    active,
    cards: (current && query.data?.items) || NO_CARDS,
    pending: active && (!current || query.isPending),
    failed: current && query.isError,
    retry: () => void query.refetch(),
  };
}
