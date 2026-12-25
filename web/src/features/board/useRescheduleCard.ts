import { QueryClient, useMutation, useQueryClient } from "@tanstack/react-query";
import { ApiError, BoardSnapshot, Card, updateTask } from "@/lib/api";
import { formatDate } from "@/lib/format";

export const snapshotKey = (boardId: string) => ["board-snapshot", boardId];

/** Finds a card in the board's snapshot or in an answer to its filters. */
export function cachedCard(client: QueryClient, boardId: string, cardId: string): Card | undefined {
  for (const [, snapshot] of client.getQueriesData<BoardSnapshot>({ queryKey: snapshotKey(boardId) })) {
    const card = snapshot?.columns.flatMap((column) => column.cards).find((item) => item.id === cardId);
    if (card) return card;
  }
  return undefined;
}

/** Applies `update` to the board's snapshot and to every answer to its filters. */
export function updateSnapshots(
  client: QueryClient,
  boardId: string,
  update: (snapshot: BoardSnapshot) => BoardSnapshot,
): void {
  client.setQueriesData<BoardSnapshot>(
    { queryKey: snapshotKey(boardId) },
    (snapshot) => snapshot && update(snapshot),
  );
}

/** Returns a snapshot copy with `patch` applied to one card. */
export function patchCardInSnapshot(snapshot: BoardSnapshot, cardId: string, patch: Partial<Card>): BoardSnapshot {
  return {
    ...snapshot,
    columns: snapshot.columns.map((column) => ({
      ...column,
      cards: column.cards.map((card) => (card.id === cardId ? { ...card, ...patch } : card)),
    })),
  };
}

export interface RescheduleInput {
  card: Card;
  dueDate: string | null;
}

interface RescheduleOptions {
  boardId: string;
  onMoved: (message: string) => void;
  onFailed: (message: string) => void;
}

/**
 * Changes a card's due date with an optimistic snapshot update.
 *
 * Every successful update bumps the task version, so quick consecutive moves
 * run one at a time (`scope`), and each reads the version the previous response
 * left in the snapshot instead of the one its card was rendered with.
 */
export function useRescheduleCard({ boardId, onMoved, onFailed }: RescheduleOptions) {
  const queryClient = useQueryClient();
  const key = snapshotKey(boardId);
  const patchCard = (cardId: string, patch: Partial<Card>) =>
    updateSnapshots(queryClient, boardId, (snapshot) => patchCardInSnapshot(snapshot, cardId, patch));

  return useMutation({
    scope: { id: `reschedule-${boardId}` },
    mutationFn: ({ card, dueDate }: RescheduleInput) => {
      const current = cachedCard(queryClient, boardId, card.id);
      return updateTask(
        card.id,
        dueDate ? { due_date: dueDate } : { clear_due_date: true },
        (current ?? card).version,
      );
    },
    // The rollback restores only the date: an earlier move in the queue may
    // have stored a newer version meanwhile.
    onMutate: async (input) => {
      await queryClient.cancelQueries({ queryKey: key });
      patchCard(input.card.id, { due_date: input.dueDate });
    },
    onSuccess: (task, input) => {
      patchCard(task.id, { version: task.version });
      const label = input.dueDate ? formatDate(input.dueDate) : "unscheduled";
      onMoved(`#${input.card.number} moved to ${label}.`);
    },
    onError: (error, input) => {
      patchCard(input.card.id, { due_date: input.card.due_date });
      let reason = error instanceof ApiError ? error.message : "Could not change the due date";
      if (error instanceof ApiError && error.code === "concurrency_conflict") {
        reason = "someone else changed this card. The board is reloading; try again.";
      }
      onFailed(`Reschedule of #${input.card.number} reverted: ${reason}`);
    },
    onSettled: (_task, _error, input) => {
      void queryClient.invalidateQueries({ queryKey: key });
      void queryClient.invalidateQueries({ queryKey: ["task", input.card.id] });
      void queryClient.invalidateQueries({ queryKey: ["tasks"] });
    },
  });
}
