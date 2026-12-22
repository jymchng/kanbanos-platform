import { useMutation, useQueryClient } from "@tanstack/react-query";
import { ApiError, BoardSnapshot, Card, updateTask } from "@/lib/api";
import { patchCardInSnapshot, snapshotKey } from "./useRescheduleCard";

/** Fields the inline editor can change. Absent fields are left untouched. */
export interface QuickEditPatch {
  title?: string;
  priority?: string;
  due_date?: string;
  clearDueDate?: boolean;
}

export interface QuickEditInput {
  card: Card;
  patch: QuickEditPatch;
}

interface QuickEditOptions {
  boardId: string;
  onSaved: (message: string) => void;
  onFailed: (message: string) => void;
}

/**
 * Saves an inline card edit with an optimistic snapshot update and a rollback
 * to the fields the board held before the edit. Edits are serialized per board
 * so a second save reads the version the first response stored.
 */
export function useQuickEditCard({ boardId, onSaved, onFailed }: QuickEditOptions) {
  const queryClient = useQueryClient();
  const key = snapshotKey(boardId);
  const patchCard = (cardId: string, patch: Partial<Card>) =>
    queryClient.setQueryData<BoardSnapshot>(
      key,
      (snapshot) => snapshot && patchCardInSnapshot(snapshot, cardId, patch),
    );
  const currentCard = (cardId: string): Card | undefined =>
    queryClient
      .getQueryData<BoardSnapshot>(key)
      ?.columns.flatMap((column) => column.cards)
      .find((item) => item.id === cardId);

  return useMutation({
    scope: { id: `quick-edit-${boardId}` },
    mutationFn: ({ card, patch }: QuickEditInput) => {
      const current = currentCard(card.id) ?? card;
      const input = {
        ...(patch.title !== undefined ? { title: patch.title } : {}),
        ...(patch.priority ? { priority: patch.priority } : {}),
        ...(patch.clearDueDate ? { clear_due_date: true } : {}),
        ...(patch.due_date ? { due_date: patch.due_date } : {}),
      };
      return updateTask(card.id, input, current.version);
    },
    onMutate: async ({ card, patch }: QuickEditInput) => {
      await queryClient.cancelQueries({ queryKey: key });
      const current = currentCard(card.id) ?? card;
      const previous = {
        title: current.title,
        priority: current.priority,
        due_date: current.due_date,
      };
      patchCard(card.id, {
        ...(patch.title !== undefined ? { title: patch.title } : {}),
        ...(patch.priority ? { priority: patch.priority as Card["priority"] } : {}),
        ...(patch.clearDueDate
          ? { due_date: undefined }
          : patch.due_date
            ? { due_date: patch.due_date }
            : {}),
      });
      return { previous };
    },
    onSuccess: (task, { card }) => {
      patchCard(card.id, { version: task.version });
      onSaved(`#${card.number} updated.`);
    },
    onError: (error, { card }, context) => {
      // Restore only the edited fields: another queued edit may have stored a
      // newer version in the meantime.
      if (context?.previous) patchCard(card.id, context.previous);
      let reason = error instanceof ApiError ? error.message : "Could not save the card";
      if (error instanceof ApiError && error.code === "concurrency_conflict") {
        reason = "someone else changed this card. The board is reloading; try again.";
      }
      onFailed(`Edit of #${card.number} reverted: ${reason}`);
    },
    onSettled: (_task, _error, { card }) => {
      void queryClient.invalidateQueries({ queryKey: key });
      void queryClient.invalidateQueries({ queryKey: ["task", card.id] });
      void queryClient.invalidateQueries({ queryKey: ["tasks"] });
    },
  });
}
