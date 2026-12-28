import { useMemo, useState } from "react";
import type { Task } from "@/lib/api";
import { useCardSearch } from "@/features/task/useCardSearch";
import { CommandPalette, type CommandPaletteProps } from "./CommandPalette";
import type { CommandItem } from "./commandPalette";

export interface CardSearchPaletteProps extends Omit<CommandPaletteProps, "search" | "onQueryChange"> {
  /** Without a workspace there are no cards to search. */
  workspaceId: string | null;
  cardsLabel: string;
  onOpenCard: (task: Task) => void;
}

/** The command palette plus a server search over every card of the workspace. */
export function CardSearchPalette({ workspaceId, cardsLabel, onOpenCard, ...palette }: CardSearchPaletteProps) {
  const [query, setQuery] = useState("");
  const found = useCardSearch(workspaceId, query);

  const items = useMemo<CommandItem[]>(
    () =>
      found.cards.map((task) => ({
        id: `task:${task.id}`,
        label: `#${task.number} ${task.title}`,
        group: cardsLabel,
        hint: task.triage_state === "pending" ? "in triage" : task.state_key,
        run: () => onOpenCard(task),
      })),
    [found.cards, cardsLabel, onOpenCard],
  );

  return (
    <CommandPalette
      {...palette}
      onQueryChange={setQuery}
      search={
        found.active ? { items, pending: found.pending, failed: found.failed, retry: found.retry } : undefined
      }
    />
  );
}
