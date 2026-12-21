import type { TaskComment, TaskHandoff, TaskHistoryEntry, TaskReview } from "@/lib/api";

// ---------------------------------------------------------------------------
// Comment threading
// ---------------------------------------------------------------------------

export interface CommentThreadNode {
  comment: TaskComment;
  children: CommentThreadNode[];
}

/**
 * Builds a comment tree from `parent_id`. The current POST endpoint does not
 * accept a parent id, so replies are posted as quoted comments; any comment
 * the backend returns with a parent id still nests correctly here.
 */
export function buildCommentThreads(comments: TaskComment[]): CommentThreadNode[] {
  const nodes = new Map<string, CommentThreadNode>();
  for (const comment of comments) nodes.set(comment.id, { comment, children: [] });
  const roots: CommentThreadNode[] = [];
  for (const comment of comments) {
    const node = nodes.get(comment.id);
    if (!node) continue;
    const parent = comment.parent_id ? nodes.get(comment.parent_id) : undefined;
    if (parent) parent.children.push(node);
    else roots.push(node);
  }
  return roots;
}

export function countThreadComments(nodes: CommentThreadNode[]): number {
  return nodes.reduce((sum, node) => sum + 1 + countThreadComments(node.children), 0);
}

// ---------------------------------------------------------------------------
// Local resolve state (no API support yet)
// ---------------------------------------------------------------------------

const RESOLVED_PREFIX = "kanbanos_resolved_comments:";

function resolvedKey(taskId: string): string {
  return `${RESOLVED_PREFIX}${taskId}`;
}

export function readResolvedComments(taskId: string): Set<string> {
  try {
    const raw = window.localStorage.getItem(resolvedKey(taskId));
    if (!raw) return new Set();
    const parsed: unknown = JSON.parse(raw);
    return new Set(Array.isArray(parsed) ? parsed.filter((id): id is string => typeof id === "string") : []);
  } catch {
    return new Set();
  }
}

export function writeResolvedComments(taskId: string, ids: Set<string>): void {
  try {
    window.localStorage.setItem(resolvedKey(taskId), JSON.stringify(Array.from(ids)));
  } catch {
    // storage unavailable; resolution stays in memory for this session
  }
}

// ---------------------------------------------------------------------------
// Activity timeline
// ---------------------------------------------------------------------------

export type TimelineKind = "transition" | "comment";

export interface TimelineEntry {
  id: string;
  kind: TimelineKind;
  at: string;
  actorId?: string;
  title: string;
  detail?: string;
  badge?: string;
}

export function buildTimeline(history: TaskHistoryEntry[], comments: TaskComment[]): TimelineEntry[] {
  const entries: TimelineEntry[] = [];
  for (const entry of history) {
    entries.push({
      id: `history-${entry.id ?? entry.seq ?? entry.at}`,
      kind: "transition",
      at: entry.at,
      actorId: entry.actor_id,
      title: entry.transition_key
        ? `${entry.from_state ?? "?"} → ${entry.to_state ?? "?"}`
        : `Created in ${entry.to_state ?? "backlog"}`,
      detail: entry.note || undefined,
      badge: entry.transition_key || "created",
    });
  }
  for (const comment of comments) {
    entries.push({
      id: `comment-${comment.id}`,
      kind: "comment",
      at: comment.created_at,
      actorId: comment.author_id,
      title: comment.internal ? "Internal note" : "Comment",
      detail: comment.body.length > 200 ? `${comment.body.slice(0, 200)}…` : comment.body,
      badge: comment.parent_id ? "reply" : undefined,
    });
  }
  return entries.sort((a, b) => new Date(b.at).getTime() - new Date(a.at).getTime());
}

// ---------------------------------------------------------------------------
// Optional review / handoff payloads
// ---------------------------------------------------------------------------

export function isRecord(value: unknown): value is Record<string, unknown> {
  return typeof value === "object" && value !== null && !Array.isArray(value);
}

/** Accepts a bare array or a common envelope key and returns record entries. */
export function asRecordList(value: unknown): Record<string, unknown>[] {
  if (Array.isArray(value)) return value.filter(isRecord);
  if (isRecord(value)) {
    for (const key of ["items", "reviews", "handoffs", "data", "results"]) {
      const nested = value[key];
      if (Array.isArray(nested)) return nested.filter(isRecord);
    }
  }
  return [];
}

function str(record: Record<string, unknown>, ...keys: string[]): string | undefined {
  for (const key of keys) {
    const value = record[key];
    if (typeof value === "string" && value.trim()) return value;
  }
  return undefined;
}

export function normalizeReview(record: Record<string, unknown>, index: number): TaskReview {
  return {
    id: str(record, "id") ?? `review-${index}`,
    verdict: str(record, "verdict", "decision", "status", "result"),
    reviewer_id: str(record, "reviewer_id", "actor_id", "author_id", "created_by"),
    note: str(record, "note", "body", "summary", "comment"),
    created_at: str(record, "created_at", "at", "timestamp"),
  };
}

export function normalizeHandoff(record: Record<string, unknown>, index: number): TaskHandoff {
  return {
    id: str(record, "id") ?? `handoff-${index}`,
    from_id: str(record, "from_id", "from_agent_id", "from_identity_id", "sender_id"),
    to_id: str(record, "to_id", "to_agent_id", "to_identity_id", "recipient_id"),
    note: str(record, "note", "body", "summary", "comment"),
    created_at: str(record, "created_at", "at", "timestamp"),
  };
}

export function verdictVariant(verdict?: string): "green" | "red" | "amber" | "slate" {
  switch ((verdict ?? "").toLowerCase()) {
    case "approved":
    case "approve":
    case "accepted":
    case "passed":
      return "green";
    case "changes_requested":
    case "request_changes":
    case "rejected":
    case "failed":
      return "red";
    case "pending":
    case "in_review":
      return "amber";
    default:
      return "slate";
  }
}
