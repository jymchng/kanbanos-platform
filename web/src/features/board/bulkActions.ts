// Runs a bulk action by applying it to each selected card independently, so a
// failure on one card never hides or rolls back the others. The UI shows the
// per-card outcomes this returns, and each success carries the step needed to
// undo it.

import type { UpdateTaskInput, WorkflowTransition } from "@/lib/api";
import { errText } from "@/lib/errors";

export interface BulkCard {
  id: string;
  number: number;
  title: string;
  version: number;
  state_key: string;
  tags?: string[];
  assignee_ids?: string[];
  archived_at?: string | null;
  cancelled_at?: string | null;
}

export type BulkAction =
  | { type: "move"; toState: string }
  | { type: "assign"; assigneeIds: string[] }
  | { type: "tag"; tag: string }
  | { type: "archive" }
  | { type: "cancel"; reason: string };

/** The subset of a task an update returns that undo needs. */
export interface BulkUpdateResult {
  version?: number;
  assignees_without_access?: string[];
}

export interface BulkActionDeps {
  transitions: (taskId: string) => Promise<WorkflowTransition[]>;
  transition: (taskId: string, transitionKey: string) => Promise<unknown>;
  update: (taskId: string, input: UpdateTaskInput, expectedVersion: number) => Promise<BulkUpdateResult>;
  archive: (taskId: string) => Promise<unknown>;
  cancel: (taskId: string, reason: string) => Promise<unknown>;
}

/** One successful card's reversal recipe. Failed cards never get one. */
export type BulkUndoStep =
  | { kind: "move"; cardId: string; number: number; title: string; fromState: string; toState: string }
  | {
      kind: "assign"; cardId: string; number: number; title: string;
      previousAssigneeIds: string[]; nextAssigneeIds: string[]; version: number;
    }
  | {
      kind: "tag"; cardId: string; number: number; title: string;
      previousTags: string[]; nextTags: string[]; version: number;
    }
  | { kind: "archive"; cardId: string; number: number; title: string }
  | { kind: "cancel"; cardId: string; number: number; title: string; reason: string };

export interface BulkOutcome {
  cardId: string;
  number: number;
  title: string;
  ok: boolean;
  error?: string;
  /** Something to know about a card that succeeded. */
  note?: string;
  /** Present only when the card succeeded and the action is reversible. */
  undo?: BulkUndoStep;
}

export interface BulkUndoDeps {
  transitions: (taskId: string) => Promise<WorkflowTransition[]>;
  transition: (taskId: string, transitionKey: string) => Promise<unknown>;
  update: (taskId: string, input: UpdateTaskInput, expectedVersion: number) => Promise<BulkUpdateResult>;
  restore: (taskId: string) => Promise<unknown>;
}

export interface BulkUndoOutcome {
  cardId: string;
  number: number;
  title: string;
  kind: BulkUndoStep["kind"];
  ok: boolean;
  error?: string;
}

async function apply(
  card: BulkCard,
  action: BulkAction,
  deps: BulkActionDeps,
  notes: Map<string, string>,
): Promise<BulkUndoStep | undefined> {
  const base = { cardId: card.id, number: card.number, title: card.title };
  switch (action.type) {
    case "move": {
      const transitions = await deps.transitions(card.id);
      const transition = transitions.find((item) => item.to === action.toState);
      if (!transition) {
        throw new Error(`No transition from ${card.state_key} to ${action.toState}`);
      }
      await deps.transition(card.id, transition.key);
      return { kind: "move", ...base, fromState: card.state_key, toState: action.toState };
    }
    case "assign": {
      const updated = await deps.update(card.id, { assignee_ids: action.assigneeIds }, card.version);
      if (updated.assignees_without_access?.length) notes.set(card.id, "assigned, but no role lets them see this card");
      return {
        kind: "assign", ...base,
        previousAssigneeIds: card.assignee_ids ?? [],
        nextAssigneeIds: action.assigneeIds,
        version: updated.version ?? card.version + 1,
      };
    }
    case "tag": {
      const tags = Array.from(new Set([...(card.tags ?? []), action.tag]));
      const updated = await deps.update(card.id, { tags }, card.version);
      return {
        kind: "tag", ...base,
        previousTags: card.tags ?? [], nextTags: tags,
        version: updated.version ?? card.version + 1,
      };
    }
    case "archive":
      await deps.archive(card.id);
      return { kind: "archive", ...base };
    case "cancel":
      await deps.cancel(card.id, action.reason);
      return { kind: "cancel", ...base, reason: action.reason };
  }
}

/** Applies the action to every card and reports each card's own result. */
export async function runBulkAction(
  cards: BulkCard[],
  action: BulkAction,
  deps: BulkActionDeps,
): Promise<BulkOutcome[]> {
  const notes = new Map<string, string>();
  const settled = await Promise.allSettled(cards.map((card) => apply(card, action, deps, notes)));
  return settled.map((result, index) => {
    const card = cards[index];
    return {
      cardId: card.id,
      number: card.number,
      title: card.title,
      ok: result.status === "fulfilled",
      note: notes.get(card.id),
      error: result.status === "rejected" ? errText(result.reason, "Unknown error") : undefined,
      undo: result.status === "fulfilled" ? result.value : undefined,
    };
  });
}

async function undoOne(step: BulkUndoStep, deps: BulkUndoDeps): Promise<void> {
  switch (step.kind) {
    case "move": {
      const transitions = await deps.transitions(step.cardId);
      const transition = transitions.find((item) => item.to === step.fromState);
      if (!transition) throw new Error(`No transition back to ${step.fromState}`);
      await deps.transition(step.cardId, transition.key);
      return;
    }
    case "assign":
      await deps.update(step.cardId, { assignee_ids: step.previousAssigneeIds }, step.version);
      return;
    case "tag":
      await deps.update(step.cardId, { tags: step.previousTags }, step.version);
      return;
    case "archive":
    case "cancel":
      await deps.restore(step.cardId);
      return;
  }
}

/**
 * Reverses the successful subset. Cards are independent again, so a card that
 * changed since the bulk action reports a conflict without stopping the rest.
 */
export async function runBulkUndo(steps: BulkUndoStep[], deps: BulkUndoDeps): Promise<BulkUndoOutcome[]> {
  const settled = await Promise.allSettled(steps.map((step) => undoOne(step, deps)));
  return settled.map((result, index) => {
    const step = steps[index];
    return {
      cardId: step.cardId,
      number: step.number,
      title: step.title,
      kind: step.kind,
      ok: result.status === "fulfilled",
      error: result.status === "rejected" ? errText(result.reason, "Unknown error") : undefined,
    };
  });
}

export interface BulkRedoDeps {
  /** Fresh card read: redo must not reuse the versions captured before the undo. */
  getTask: (taskId: string) => Promise<BulkCard>;
  transitions: (taskId: string) => Promise<WorkflowTransition[]>;
  transition: (taskId: string, transitionKey: string) => Promise<unknown>;
  update: (taskId: string, input: UpdateTaskInput, expectedVersion: number) => Promise<BulkUpdateResult>;
  archive: (taskId: string) => Promise<unknown>;
  cancel: (taskId: string, reason: string) => Promise<unknown>;
}

export interface BulkRedoOutcome {
  cardId: string;
  number: number;
  title: string;
  ok: boolean;
  error?: string;
}

function sameValues(left: string[], right: string[]): boolean {
  const a = [...left].sort();
  const b = [...right].sort();
  return a.length === b.length && a.every((value, index) => value === b[index]);
}

async function redoOne(step: BulkUndoStep, deps: BulkRedoDeps): Promise<void> {
  const card = await deps.getTask(step.cardId);
  switch (step.kind) {
    case "move": {
      if (card.state_key !== step.fromState) {
        throw new Error(`card moved to ${card.state_key} since the undo`);
      }
      const transitions = await deps.transitions(card.id);
      const transition = transitions.find((item) => item.to === step.toState);
      if (!transition) throw new Error(`No transition from ${card.state_key} to ${step.toState}`);
      await deps.transition(card.id, transition.key);
      return;
    }
    case "assign": {
      if (!sameValues(card.assignee_ids ?? [], step.previousAssigneeIds)) {
        throw new Error("assignees changed since the undo");
      }
      await deps.update(card.id, { assignee_ids: step.nextAssigneeIds }, card.version);
      return;
    }
    case "tag": {
      if (!sameValues(card.tags ?? [], step.previousTags)) {
        throw new Error("tags changed since the undo");
      }
      await deps.update(card.id, { tags: step.nextTags }, card.version);
      return;
    }
    case "archive":
      if (card.archived_at) throw new Error("card is already archived");
      await deps.archive(card.id);
      return;
    case "cancel":
      if (card.cancelled_at) throw new Error("card is already cancelled");
      await deps.cancel(card.id, step.reason);
      return;
  }
}

/** Reapplies the undone actions, skipping cards that changed since the undo. */
export async function runBulkRedo(steps: BulkUndoStep[], deps: BulkRedoDeps): Promise<BulkRedoOutcome[]> {
  const settled = await Promise.allSettled(steps.map((step) => redoOne(step, deps)));
  return settled.map((result, index) => {
    const step = steps[index];
    return {
      cardId: step.cardId,
      number: step.number,
      title: step.title,
      ok: result.status === "fulfilled",
      error: result.status === "rejected" ? errText(result.reason, "Unknown error") : undefined,
    };
  });
}
