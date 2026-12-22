import { useCallback, useEffect, useRef, useState } from "react";
import { useMutation, useQueryClient } from "@tanstack/react-query";
import { ApiError, BoardSnapshot, Card, Task, UpdateTaskInput, getTask, updateTask } from "@/lib/api";
import { patchCardInSnapshot, snapshotKey } from "./useRescheduleCard";
import { useRedoWindow } from "./useRedoWindow";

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

export type EditableField = "title" | "priority" | "due_date";
type FieldValues = Partial<Record<EditableField, string | null>>;

/** How long an inline edit can be undone. */
export const INLINE_UNDO_WINDOW_MS = 10_000;

export interface QuickEditUndo {
  id: number;
  cardId: string;
  number: number;
  fields: EditableField[];
  previous: FieldValues;
  applied: FieldValues;
  /** Version returned by the edit, used as expected_version for the undo. */
  version: number;
  expiresAt: number;
}

export interface QuickEditUndoOutcome {
  ok: boolean;
  reversed: EditableField[];
  conflicts: { field: EditableField; reason: string }[];
}

export type QuickEditRedoOutcome = QuickEditUndoOutcome;

const normalize = (value: unknown): string | null =>
  value === undefined || value === null || value === "" ? null : String(value);

/**
 * Saves an inline card edit with an optimistic snapshot update and a rollback
 * to the fields the board held before the edit. Edits are serialized per board
 * so a second save reads the version the first response stored.
 *
 * A successful edit also opens a short undo window. Undo uses the version the
 * edit returned, skips fields that changed again in the meantime (reporting
 * them individually) and can be consumed only once.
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

  const [undoOffer, setUndoOffer] = useState<QuickEditUndo | null>(null);
  const [undoOutcome, setUndoOutcome] = useState<QuickEditUndoOutcome | null>(null);
  const [redoOutcome, setRedoOutcome] = useState<QuickEditRedoOutcome | null>(null);
  const undoTimer = useRef<number | null>(null);
  const undoConsumed = useRef<number | null>(null);
  const nextUndoId = useRef(0);

  const clearUndoTimer = useCallback(() => {
    if (undoTimer.current !== null) {
      window.clearTimeout(undoTimer.current);
      undoTimer.current = null;
    }
  }, []);

  const offerUndo = useCallback(
    (entry: Omit<QuickEditUndo, "id" | "expiresAt">) => {
      clearUndoTimer();
      const id = (nextUndoId.current += 1);
      setUndoOutcome(null);
      setUndoOffer({ ...entry, id, expiresAt: Date.now() + INLINE_UNDO_WINDOW_MS });
      undoTimer.current = window.setTimeout(() => {
        undoTimer.current = null;
        setUndoOffer((current) => (current?.id === id ? null : current));
      }, INLINE_UNDO_WINDOW_MS);
    },
    [clearUndoTimer],
  );

  const edit = useMutation({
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
      const fields: EditableField[] = [
        ...(patch.title !== undefined ? (["title"] as const) : []),
        ...(patch.priority ? (["priority"] as const) : []),
        ...(patch.due_date || patch.clearDueDate ? (["due_date"] as const) : []),
      ];
      const applied: FieldValues = {};
      if (fields.includes("title")) applied.title = patch.title ?? current.title;
      if (fields.includes("priority")) applied.priority = patch.priority ?? current.priority ?? null;
      if (fields.includes("due_date")) {
        applied.due_date = patch.clearDueDate ? null : (patch.due_date ?? current.due_date ?? null);
      }
      patchCard(card.id, {
        ...(patch.title !== undefined ? { title: patch.title } : {}),
        ...(patch.priority ? { priority: patch.priority as Card["priority"] } : {}),
        ...(patch.clearDueDate
          ? { due_date: undefined }
          : patch.due_date
            ? { due_date: patch.due_date }
            : {}),
      });
      return { previous, applied, fields };
    },
    onSuccess: (task, { card }, context) => {
      patchCard(card.id, { version: task.version });
      onSaved(`#${card.number} updated.`);
      if (context && context.fields.length > 0) {
        offerUndo({
          cardId: card.id,
          number: card.number,
          fields: context.fields,
          previous: context.previous,
          applied: context.applied,
          version: task.version,
        });
      }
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

  const redo = useMutation({
    mutationFn: async (offer: QuickEditUndo): Promise<QuickEditRedoOutcome> => {
      const current = await getTask(offer.cardId);
      const conflicts: QuickEditRedoOutcome["conflicts"] = [];
      const reapplying: EditableField[] = [];
      const patch: UpdateTaskInput = {};
      for (const field of offer.fields) {
        if (normalize(current[field]) !== normalize(offer.previous[field])) {
          conflicts.push({ field, reason: "changed since the undo" });
          continue;
        }
        if (field === "title") patch.title = offer.applied.title ?? current.title;
        else if (field === "priority") patch.priority = offer.applied.priority ?? "";
        else if (field === "due_date") {
          if (offer.applied.due_date) patch.due_date = offer.applied.due_date;
          else patch.clear_due_date = true;
        }
        reapplying.push(field);
      }
      if (reapplying.length === 0) return { ok: false, reversed: [], conflicts };

      try {
        const task = await updateTask(offer.cardId, patch, current.version);
        patchCard(offer.cardId, {
          ...(patch.title !== undefined ? { title: patch.title } : {}),
          ...(patch.priority !== undefined ? { priority: patch.priority as Card["priority"] } : {}),
          ...(patch.clear_due_date
            ? { due_date: undefined }
            : patch.due_date
              ? { due_date: patch.due_date }
              : {}),
          version: task.version,
        });
        return { ok: conflicts.length === 0, reversed: reapplying, conflicts };
      } catch (error) {
        const reason =
          error instanceof ApiError
            ? error.code === "concurrency_conflict"
              ? "version conflict; someone else changed this card"
              : error.message
            : "could not redo the edit";
        return {
          ok: false,
          reversed: [],
          conflicts: [...conflicts, ...reapplying.map((field) => ({ field, reason }))],
        };
      }
    },
    onSuccess: (outcome, offer) => {
      setRedoOutcome(outcome);
      if (outcome.reversed.length > 0) {
        void queryClient.invalidateQueries({ queryKey: key });
        void queryClient.invalidateQueries({ queryKey: ["task", offer.cardId] });
        void queryClient.invalidateQueries({ queryKey: ["tasks"] });
      }
    },
  });
  const redoWindow = useRedoWindow<QuickEditUndo>((payload) => redo.mutate(payload));

  const undo = useMutation({
    mutationFn: async (offer: QuickEditUndo): Promise<QuickEditUndoOutcome> => {
      const current = currentCard(offer.cardId);
      if (!current) {
        return {
          ok: false,
          reversed: [],
          conflicts: offer.fields.map((field) => ({ field, reason: "card is no longer on the board" })),
        };
      }
      const conflicts: QuickEditUndoOutcome["conflicts"] = [];
      const reversing: EditableField[] = [];
      const patch: UpdateTaskInput = {};
      for (const field of offer.fields) {
        if (normalize(current[field]) !== normalize(offer.applied[field])) {
          conflicts.push({ field, reason: "changed since the edit" });
          continue;
        }
        if (field === "title" && offer.previous.title !== undefined) {
          patch.title = offer.previous.title ?? "";
        } else if (field === "priority") {
          patch.priority = offer.previous.priority ?? "";
        } else if (field === "due_date") {
          if (offer.previous.due_date) patch.due_date = offer.previous.due_date;
          else patch.clear_due_date = true;
        }
        reversing.push(field);
      }
      if (reversing.length === 0) return { ok: false, reversed: [], conflicts };

      try {
        const task: Task = await updateTask(offer.cardId, patch, current.version);
        patchCard(offer.cardId, {
          ...(patch.title !== undefined ? { title: patch.title } : {}),
          ...(patch.priority !== undefined ? { priority: patch.priority as Card["priority"] } : {}),
          ...(patch.clear_due_date
            ? { due_date: undefined }
            : patch.due_date
              ? { due_date: patch.due_date }
              : {}),
          version: task.version,
        });
        return { ok: conflicts.length === 0, reversed: reversing, conflicts };
      } catch (error) {
        const reason =
          error instanceof ApiError
            ? error.code === "concurrency_conflict"
              ? "version conflict; someone else changed this card"
              : error.message
            : "could not undo the edit";
        return {
          ok: false,
          reversed: [],
          conflicts: [...conflicts, ...reversing.map((field) => ({ field, reason }))],
        };
      }
    },
    onSuccess: (outcome, offer) => {
      setUndoOutcome(outcome);
      if (outcome.reversed.length > 0) {
        redoWindow.offerRedo(offer);
        void queryClient.invalidateQueries({ queryKey: key });
        void queryClient.invalidateQueries({ queryKey: ["task", offer.cardId] });
        void queryClient.invalidateQueries({ queryKey: ["tasks"] });
      }
    },
  });

  const requestUndo = useCallback(() => {
    const current = undoOffer;
    if (!current || undoConsumed.current === current.id || Date.now() >= current.expiresAt) return;
    undoConsumed.current = current.id;
    clearUndoTimer();
    setUndoOffer(null);
    undo.mutate(current);
  }, [undoOffer, undo, clearUndoTimer]);

  const dismissUndo = useCallback(() => {
    clearUndoTimer();
    setUndoOffer(null);
    setUndoOutcome(null);
    setRedoOutcome(null);
    redoWindow.dismiss();
  }, [clearUndoTimer, redoWindow]);

  useEffect(() => clearUndoTimer, [clearUndoTimer]);

  return {
    edit,
    undoOffer,
    undoOutcome,
    undoPending: undo.isPending,
    undo: requestUndo,
    dismissUndo,
    redoOffer: redoWindow.offer,
    redoOutcome,
    redoPending: redo.isPending,
    redo: redoWindow.redo,
  };
}
