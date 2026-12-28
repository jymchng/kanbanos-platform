import type { QueryClient } from "@tanstack/react-query";
import type { DomainEvent } from "@/lib/ws";

/**
 * Drops a card that moved out of this person's sight: what is known about it is
 * thrown away, so an open panel asks again and learns that it is gone, and the
 * lists that may hold it are loaded again.
 */
export function forgetRemovedCard(queryClient: QueryClient, event: DomainEvent): void {
  if (!event.removed || !event.aggregate_id) return;
  const id = event.aggregate_id;
  void queryClient.resetQueries({ predicate: ({ queryKey: [name, key] }) => key === id && String(name).startsWith("task") });
  for (const list of ["tasks", "board-snapshot", "triage", "review-queue"]) {
    void queryClient.invalidateQueries({ queryKey: [list] });
  }
}
