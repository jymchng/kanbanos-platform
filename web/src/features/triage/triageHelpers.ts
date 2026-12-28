import type { Task, TriageAction, TriageBatch } from "@/lib/api";
import { formatNumber } from "@/lib/format";

export interface TriageDraft {
  assigneeIds: string[];
  duplicateOfTaskId: string;
  note: string;
}

export const emptyTriageDraft: TriageDraft = {
  assigneeIds: [],
  duplicateOfTaskId: "",
  note: "",
};

/** Adds an id when missing, removes it when present. */
export function toggleId(ids: string[], id: string): string[] {
  return ids.includes(id) ? ids.filter((entry) => entry !== id) : [...ids, id];
}

/** Selects every id, or clears the selection when all are already selected. */
export function toggleAll(ids: string[], all: string[]): string[] {
  return all.every((id) => ids.includes(id)) ? [] : [...all];
}

export function triageActionLabel(action: TriageAction): string {
  switch (action) {
    case "accept":
      return "Accept";
    case "assign":
      return "Assign";
    case "duplicate":
      return "Mark duplicate";
    case "decline":
      return "Decline";
  }
}

/** Client-side pre-flight; the server repeats every one of these checks. */
export function triageValidationError(action: TriageAction, draft: TriageDraft): string | null {
  if (action === "assign" && draft.assigneeIds.length === 0) return "Pick at least one assignee.";
  if (action === "duplicate" && draft.duplicateOfTaskId.trim() === "") return "Choose the original card.";
  if (action === "decline" && draft.note.trim().length < 3) return "A decline needs a note of at least 3 characters.";
  return null;
}

/** Human summary of a batch response, including per-card failures. */
export function triageBatchSummary(batch: TriageBatch, cards: Pick<Task, "id" | "number">[]): string {
  const numbers = new Map(cards.map((card) => [card.id, card.number]));
  const parts = [`${formatNumber(batch.succeeded)} ${batch.succeeded === 1 ? "card" : "cards"} updated`];
  if (batch.failed > 0) parts.push(`${formatNumber(batch.failed)} failed`);
  const errors = batch.results
    .filter((result) => result.error)
    .map((result) => `${numbers.has(result.task_id) ? `#${numbers.get(result.task_id)}` : "A card"}: ${result.error}`)
    .slice(0, 3);
  return errors.length > 0 ? `${parts.join(", ")}. ${errors.join("; ")}` : parts.join(", ");
}
