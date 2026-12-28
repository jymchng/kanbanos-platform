import { useMemo, useState } from "react";
import { useQuery } from "@tanstack/react-query";
import { listTasks, type Task } from "@/lib/api";
import { useDebouncedValue } from "@/lib/useDebouncedValue";
import { CommandPalette, type CommandPaletteProps } from "./CommandPalette";
import type { CommandItem } from "./commandPalette";

const SEARCH_PAUSE_MS = 200;
const MAX_CARDS = 8;

export interface CardSearchPaletteProps extends Omit<CommandPaletteProps, "search" | "onQueryChange"> {
  /** Without a workspace there are no cards to search. */
  workspaceId: string | null;
  cardsLabel: string;
  onOpenCard: (task: Task) => void;
}

/** The command palette plus a server search over every card of the workspace. */
export function CardSearchPalette({ workspaceId, cardsLabel, onOpenCard, ...palette }: CardSearchPaletteProps) {
  const [query, setQuery] = useState("");
  const typed = query.trim();
  const term = useDebouncedValue(typed, SEARCH_PAUSE_MS);
  const enabled = Boolean(workspaceId) && term !== "";
  const cards = useQuery({
    queryKey: ["tasks", "find", workspaceId, term],
    queryFn: ({ signal }) => listTasks({ workspace_id: workspaceId ?? undefined, find: term, limit: MAX_CARDS }, signal),
    enabled,
    staleTime: 10_000,
  });

  const items = useMemo<CommandItem[]>(
    () =>
      (cards.data?.items ?? []).map((task) => ({
        id: `task:${task.id}`,
        label: `#${task.number} ${task.title}`,
        group: cardsLabel,
        hint: task.triage_state === "pending" ? "in triage" : task.state_key,
        run: () => onOpenCard(task),
      })),
    [cards.data, cardsLabel, onOpenCard],
  );

  // Results of an earlier text must not be offered for the text now typed.
  const current = typed !== "" && typed === term;
  return (
    <CommandPalette
      {...palette}
      onQueryChange={setQuery}
      search={
        workspaceId && typed !== ""
          ? {
              items: current ? items : [],
              pending: !current || cards.isPending,
              failed: current && cards.isError,
              retry: () => void cards.refetch(),
            }
          : undefined
      }
    />
  );
}
