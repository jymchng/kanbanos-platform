import type { BoardSnapshot, Task, WorkflowTransition } from "@/lib/api";

/** States that mean a task is waiting on a human or agent review decision. */
export function isReviewState(state?: string | null): boolean {
  const value = (state ?? "").toLowerCase();
  if (!value) return false;
  return (
    value.includes("review") ||
    value.includes("approval") ||
    value.includes("changes_requested") ||
    value.includes("pending_approval")
  );
}

export type ReviewAction = "approve" | "request_changes";

export interface ReviewItem {
  id: string;
  number?: number;
  title: string;
  stateKey: string;
  priority?: string;
  assigneeIds: string[];
  boardName?: string;
  origin: "board" | "task-list";
}

/**
 * Collects review work from board snapshots (preferred: it carries column
 * context) and falls back to the task list for tasks that are not on a board.
 */
export function buildReviewItems(snapshots: Array<BoardSnapshot | undefined>, tasks: Task[]): ReviewItem[] {
  const items = new Map<string, ReviewItem>();

  for (const snapshot of snapshots) {
    if (!snapshot) continue;
    for (const column of snapshot.columns) {
      const columnIsReview =
        (column.column.state_keys ?? []).some(isReviewState) ||
        isReviewState(column.column.key) ||
        /review|approv/i.test(column.column.label ?? "");
      for (const card of column.cards) {
        if (!columnIsReview && !isReviewState(card.state_key)) continue;
        items.set(card.id, {
          id: card.id,
          number: card.number,
          title: card.title,
          stateKey: card.state_key,
          priority: card.priority,
          assigneeIds: card.assignee_ids ?? [],
          boardName: snapshot.definition.name,
          origin: "board",
        });
      }
    }
  }

  for (const task of tasks) {
    if (!isReviewState(task.state_key) || items.has(task.id)) continue;
    items.set(task.id, {
      id: task.id,
      number: task.number,
      title: task.title,
      stateKey: task.state_key,
      priority: task.priority,
      assigneeIds: task.assignee_ids ?? [],
      origin: "task-list",
    });
  }

  return Array.from(items.values()).sort((a, b) => (a.number ?? 0) - (b.number ?? 0));
}

function actionScore(transition: WorkflowTransition, action: ReviewAction): number {
  const text = `${transition.key} ${transition.label ?? ""} ${transition.to} ${transition.description ?? ""}`.toLowerCase();
  if (action === "approve") {
    if (/approv|accept|lgtm|sign.?off/.test(text)) return 3;
    if (/pass|complete|done|test/.test(text)) return 2;
    if (/next|forward/.test(text)) return 1;
    return 0;
  }
  if (/request.?change|changes_requested|rework|revise/.test(text)) return 3;
  if (/reject|return|block|fail/.test(text)) return 2;
  return 0;
}

/** Suggested transitions first; the full list stays available as a fallback. */
export function rankReviewTransitions(transitions: WorkflowTransition[], action: ReviewAction): WorkflowTransition[] {
  return [...transitions]
    .map((transition) => ({ transition, score: actionScore(transition, action) }))
    .sort((a, b) => b.score - a.score)
    .map((entry) => entry.transition);
}
