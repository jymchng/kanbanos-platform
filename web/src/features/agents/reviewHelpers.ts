import type { BoardSnapshot, ReviewQueueItem, Task, WorkflowTransition } from "@/lib/api";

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
  typeKey?: string;
  assigneeIds: string[];
  boardId?: string | null;
  boardName?: string;
  origin: "board" | "task-list";
  /** True when the platform review queue has a pending request for me. */
  requestedFromMe?: boolean;
  /** Review request row backing `requestedFromMe` (one per task/reviewer). */
  reviewId?: string;
  reviewStatus?: string;
  requestedBy?: string;
  requestedAt?: string;
}

/**
 * Collects review work from board snapshots (preferred: it carries column
 * context) and falls back to the task list for tasks that are not on a board.
 * The caller's review queue marks items that were requested from them and can
 * add tasks that are not on any board yet.
 */
export function buildReviewItems(
  snapshots: Array<BoardSnapshot | undefined>,
  tasks: Task[],
  queueItems: ReviewQueueItem[] = [],
  boardNames?: Map<string, string>,
): ReviewItem[] {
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
          typeKey: card.type_key,
          assigneeIds: card.assignee_ids ?? [],
          boardId: snapshot.definition.id,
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
      typeKey: task.type_key,
      assigneeIds: task.assignee_ids ?? [],
      boardId: task.board_id,
      boardName: task.board_id ? boardNames?.get(task.board_id) : undefined,
      origin: "task-list",
    });
  }

  for (const queued of queueItems) {
    const existing = items.get(queued.task_id);
    if (existing) {
      existing.requestedFromMe = true;
      existing.reviewId = queued.id;
      existing.reviewStatus = queued.status;
      existing.requestedBy = queued.requested_by;
      existing.requestedAt = queued.requested_at;
      existing.typeKey = existing.typeKey ?? queued.task_type_key;
      existing.boardId = existing.boardId ?? queued.board_id;
      if (!existing.boardName && queued.board_id) existing.boardName = boardNames?.get(queued.board_id);
      continue;
    }
    items.set(queued.task_id, {
      id: queued.task_id,
      title: queued.task_title,
      stateKey: queued.task_state_key,
      priority: queued.task_priority,
      typeKey: queued.task_type_key,
      assigneeIds: [],
      boardId: queued.board_id,
      boardName: queued.board_id ? boardNames?.get(queued.board_id) : undefined,
      origin: "task-list",
      requestedFromMe: true,
      reviewId: queued.id,
      reviewStatus: queued.status,
      requestedBy: queued.requested_by,
      requestedAt: queued.requested_at,
    });
  }

  // Known task numbers ascend; queue-only items without a number go last.
  const sortNumber = (value?: number) => value ?? Number.MAX_SAFE_INTEGER;
  return Array.from(items.values()).sort((a, b) => sortNumber(a.number) - sortNumber(b.number));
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

/** Clamped list cursor used by j/k and arrow navigation. */
export function moveReviewIndex(current: number, length: number, delta: number): number {
  if (length <= 0) return 0;
  const next = current + delta;
  if (next < 0) return 0;
  if (next >= length) return length - 1;
  return next;
}
