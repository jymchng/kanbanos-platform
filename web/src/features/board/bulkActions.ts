// Runs a bulk action by applying it to each selected card independently, so a
// failure on one card never hides or rolls back the others. The UI shows the
// per-card outcomes this returns, and each success carries the step needed to
// undo it.

import type { UpdateTaskInput, WorkflowTransition } from "@/lib/api";

export interface BulkCard {
  id: string;
  number: number;
  title: string;
  version: number;
  state_key: string;
  tags?: string[];
  assignee_ids?: string[];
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
  | { kind: "assign"; cardId: string; number: number; title: string; previousAssigneeIds: string[]; version: number }
  | { kind: "tag"; cardId: string; number: number; title: string; previousTags: string[]; version: number }
  | { kind: "archive"; cardId: string; number: number; title: string }
  | { kind: "cancel"; cardId: string; number: number; title: string };

export interface BulkOutcome {
  cardId: string;
  number: number;
  title: string;
  ok: boolean;
  error?: string;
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

function errorMessage(reason: unknown): string {
  if (reason instanceof Error) return reason.message;
  if (typeof reason === "string" && reason.trim()) return reason;
  return "Unknown error";
}

async function apply(card: BulkCard, action: BulkAction, deps: BulkActionDeps): Promise<BulkUndoStep | undefined> {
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
      return {
        kind: "assign", ...base,
        previousAssigneeIds: card.assignee_ids ?? [],
        version: updated.version ?? card.version + 1,
      };
    }
    case "tag": {
      const tags = Array.from(new Set([...(card.tags ?? []), action.tag]));
      const updated = await deps.update(card.id, { tags }, card.version);
      return { kind: "tag", ...base, previousTags: card.tags ?? [], version: updated.version ?? card.version + 1 };
    }
    case "archive":
      await deps.archive(card.id);
      return { kind: "archive", ...base };
    case "cancel":
      await deps.cancel(card.id, action.reason);
      return { kind: "cancel", ...base };
  }
}

/** Applies the action to every card and reports each card's own result. */
export async function runBulkAction(
  cards: BulkCard[],
  action: BulkAction,
  deps: BulkActionDeps,
): Promise<BulkOutcome[]> {
  const settled = await Promise.allSettled(cards.map((card) => apply(card, action, deps)));
  return settled.map((result, index) => {
    const card = cards[index];
    return {
      cardId: card.id,
      number: card.number,
      title: card.title,
      ok: result.status === "fulfilled",
      error: result.status === "rejected" ? errorMessage(result.reason) : undefined,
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
      error: result.status === "rejected" ? errorMessage(result.reason) : undefined,
    };
  });
}
