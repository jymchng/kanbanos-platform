import { useQueryClient } from "@tanstack/react-query";
import { ApiError, BoardSnapshot, Task, transitionTask } from "@/lib/api";
import { useOfflineMutation } from "@/lib/offline";
import { patchCardInSnapshot, snapshotKey, updateSnapshots } from "./useRescheduleCard";

/**
 * Moves a card to `toState` in a snapshot copy, keeping WIP counters coherent.
 * The transition API remains the source of truth; callers restore the previous
 * snapshot if it rejects.
 */
export function moveCardInSnapshot(snapshot: BoardSnapshot, cardId: string, toState: string): BoardSnapshot {
  const columns = snapshot.columns.map((column) => ({ ...column, cards: [...column.cards] }));
  const source = columns.find((column) => column.cards.some((card) => card.id === cardId));
  const moved = source?.cards.find((card) => card.id === cardId);
  if (!source || !moved || moved.state_key === toState) return snapshot;
  const target = columns.find((column) => column.column.state_keys.includes(toState));
  if (!target) return snapshot;

  source.cards = source.cards.filter((card) => card.id !== cardId);
  target.cards.push({ ...moved, state_key: toState });

  // Adjust the server's counts instead of recounting: a truncated snapshot does
  // not hold every card, and cancelled cards never count towards WIP.
  const active = moved.cancelled_at ? 0 : 1;
  for (const [column, step] of [
    [source, -1],
    [target, 1],
  ] as const) {
    column.wip_usage += step * active;
    if (column.card_count !== undefined) column.card_count += step;
    column.over_limit =
      column.wip_limit !== null && column.wip_limit !== undefined && column.wip_usage > column.wip_limit;
  }
  return { ...snapshot, columns };
}

export interface MoveCardInput {
  taskId: string;
  cardNumber: number;
  transitionKey: string;
  toState: string;
  targetLabel: string;
}

interface MoveCardOptions {
  boardId: string;
  onMoved: (input: MoveCardInput) => void;
  onFailed: (message: string, input: MoveCardInput) => void;
}

function failureReason(error: unknown): string {
  if (error instanceof ApiError) {
    if (error.code === "concurrency_conflict" || error.status === 409) {
      return "someone else changed this card. The board is reloading; try again.";
    }
    return error.message;
  }
  return "Could not move the card";
}

/**
 * Moves a card between columns with an optimistic snapshot update. A rejected
 * transition restores the previous snapshot and reports why; the settled
 * handler then reloads the board and the card's transitions so a conflict
 * reconciles against the server instead of a stale copy.
 */
export function useMoveCard({ boardId, onMoved, onFailed }: MoveCardOptions) {
  const queryClient = useQueryClient();
  const key = snapshotKey(boardId);

  return useOfflineMutation({
    // Every move bumps the task version; run them one at a time per board so
    // a quick second drag reads the snapshot the first response left behind.
    scope: { id: `move-card-${boardId}` },
    mutationFn: (input: MoveCardInput) => transitionTask(input.taskId, input.transitionKey),
    onMutate: async (input) => {
      await queryClient.cancelQueries({ queryKey: key });
      const previous = queryClient.getQueriesData<BoardSnapshot>({ queryKey: key });
      updateSnapshots(queryClient, boardId, (snapshot) => moveCardInSnapshot(snapshot, input.taskId, input.toState));
      return { previous };
    },
    onSuccess: (task: Task, input) => {
      // Reconcile with the server row: it may have landed in a different
      // state than the optimistic guess, and its version supersedes ours.
      updateSnapshots(queryClient, boardId, (snapshot) => {
        const reconciled = moveCardInSnapshot(snapshot, task.id, task.state_key);
        return patchCardInSnapshot(reconciled, task.id, { version: task.version, state_key: task.state_key });
      });
      onMoved(input);
    },
    onError: (error, input, context) => {
      for (const [previousKey, snapshot] of context?.previous ?? []) queryClient.setQueryData(previousKey, snapshot);
      onFailed(`Move of #${input.cardNumber} reverted: ${failureReason(error)}`, input);
    },
    onSettled: (_task, _error, input) => {
      void queryClient.invalidateQueries({ queryKey: key });
      void queryClient.invalidateQueries({ queryKey: ["task", input.taskId] });
      void queryClient.invalidateQueries({ queryKey: ["task-transitions", input.taskId] });
    },
  });
}
