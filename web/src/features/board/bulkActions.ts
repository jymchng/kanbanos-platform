// Runs a bulk action by applying it to each selected card independently, so a
// failure on one card never hides or rolls back the others. The UI shows the
// per-card outcomes this returns.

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

export interface BulkActionDeps {
  transitions: (taskId: string) => Promise<WorkflowTransition[]>;
  transition: (taskId: string, transitionKey: string) => Promise<unknown>;
  update: (taskId: string, input: UpdateTaskInput, expectedVersion: number) => Promise<unknown>;
  archive: (taskId: string) => Promise<unknown>;
  cancel: (taskId: string, reason: string) => Promise<unknown>;
}

export interface BulkOutcome {
  cardId: string;
  number: number;
  title: string;
  ok: boolean;
  error?: string;
}

function errorMessage(reason: unknown): string {
  if (reason instanceof Error) return reason.message;
  if (typeof reason === "string" && reason.trim()) return reason;
  return "Unknown error";
}

async function apply(card: BulkCard, action: BulkAction, deps: BulkActionDeps): Promise<void> {
  switch (action.type) {
    case "move": {
      const transitions = await deps.transitions(card.id);
      const transition = transitions.find((item) => item.to === action.toState);
      if (!transition) {
        throw new Error(`No transition from ${card.state_key} to ${action.toState}`);
      }
      await deps.transition(card.id, transition.key);
      return;
    }
    case "assign":
      await deps.update(card.id, { assignee_ids: action.assigneeIds }, card.version);
      return;
    case "tag": {
      const tags = Array.from(new Set([...(card.tags ?? []), action.tag]));
      await deps.update(card.id, { tags }, card.version);
      return;
    }
    case "archive":
      await deps.archive(card.id);
      return;
    case "cancel":
      await deps.cancel(card.id, action.reason);
      return;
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
    };
  });
}
