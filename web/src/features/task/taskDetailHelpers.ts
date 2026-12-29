import { isUuidV4 } from "@/lib/uuid";
import type { ReviewRequestRecord, Task, TaskComment, TaskHandoff, TaskHistoryEntry } from "@/lib/api";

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

/** Flattens nested `replies` from the API into one chronological list. */
export function flattenCommentTrees(comments: TaskComment[]): TaskComment[] {
  const out: TaskComment[] = [];
  const seen = new Set<string>();
  const walk = (list: TaskComment[]) => {
    for (const comment of list) {
      if (seen.has(comment.id)) continue;
      seen.add(comment.id);
      out.push(comment);
      if (comment.replies?.length) walk(comment.replies);
    }
  };
  walk(comments);
  return out;
}

/** Flattens every loaded cursor page and de-duplicates by comment id. */
export function flattenCommentPages(pages: { items: TaskComment[] }[] | undefined): TaskComment[] {
  if (!pages) return [];
  const byId = new Map<string, TaskComment>();
  for (const page of pages) {
    for (const comment of flattenCommentTrees(page.items)) byId.set(comment.id, comment);
  }
  return Array.from(byId.values()).sort(
    (a, b) => new Date(a.created_at).getTime() - new Date(b.created_at).getTime() || a.id.localeCompare(b.id),
  );
}

export interface ThreadRow {
  comment: TaskComment;
  depth: number;
  /** Replies hidden because a resolved node is collapsed. */
  hiddenReplies: number;
}

/**
 * Flattens the thread tree into the rows a virtualized list renders. Resolved
 * comments collapse their subtree unless the user expanded them.
 */
export function flattenThreadRows(
  threads: CommentThreadNode[],
  expanded: ReadonlySet<string>,
): ThreadRow[] {
  const rows: ThreadRow[] = [];
  const walk = (nodes: CommentThreadNode[], depth: number) => {
    for (const node of nodes) {
      const collapsed = !!node.comment.resolved_at && !expanded.has(node.comment.id);
      rows.push({
        comment: node.comment,
        depth,
        hiddenReplies: collapsed ? countThreadComments(node.children) : 0,
      });
      if (!collapsed) walk(node.children, Math.min(depth + 1, 4));
    }
  };
  walk(threads, 0);
  return rows;
}

// ---------------------------------------------------------------------------
// Comment pages (React Query infinite cache)
// ---------------------------------------------------------------------------

export interface CommentPages {
  pages: { items: TaskComment[]; nextCursor: string | null; hasMore: boolean; limit: number }[];
  pageParams: unknown[];
}

/** Maps every comment in an infinite query cache; `null` removes it. */
export function updateCommentPages(
  data: CommentPages | undefined,
  update: (comment: TaskComment) => TaskComment | null,
): CommentPages | undefined {
  if (!data) return data;
  let changed = false;
  const pages = data.pages.map((page) => {
    let pageChanged = false;
    const items: TaskComment[] = [];
    for (const comment of page.items) {
      const next = update(comment);
      if (next !== comment) pageChanged = true;
      if (next) items.push(next);
    }
    if (!pageChanged) return page;
    changed = true;
    return { ...page, items };
  });
  return changed ? { ...data, pages } : data;
}

/** Appends a comment to the newest loaded page, creating one if needed. */
export function appendCommentToPages(
  data: CommentPages | undefined,
  comment: TaskComment,
): CommentPages {
  if (!data || data.pages.length === 0) {
    return {
      pages: [{ items: [comment], nextCursor: null, hasMore: false, limit: 0 }],
      pageParams: [null],
    };
  }
  const pages = data.pages.slice();
  const last = pages[pages.length - 1];
  pages[pages.length - 1] = { ...last, items: [...last.items, comment] };
  return { ...data, pages };
}

// ---------------------------------------------------------------------------
// Activity timeline
// ---------------------------------------------------------------------------

/** Who wrote a comment: a person, an agent, or the rule that did it. */
export function commentAuthor(comment: TaskComment, nameOf: (identityId: string) => string): string {
  return comment.automation?.rule_name || nameOf(comment.author_id);
}

export type TimelineKind = "transition" | "comment";

export interface TimelineEntry {
  id: string;
  kind: TimelineKind;
  at: string;
  actorId?: string;
  /** Who did it, if that is no identity. */
  actorName?: string;
  title: string;
  detail?: string;
  badge?: string;
  commentId?: string;
  /** Transition metadata used by the revert action. */
  historyId?: string;
  fromState?: string;
  toState?: string;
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
      historyId: entry.id,
      fromState: entry.from_state ?? undefined,
      toState: entry.to_state,
    });
  }
  for (const comment of comments) {
    entries.push({
      id: `comment-${comment.id}`,
      kind: "comment",
      at: comment.created_at,
      actorId: comment.author_id,
      actorName: comment.automation?.rule_name,
      title: comment.internal ? "Internal note" : "Comment",
      detail: comment.body.length > 200 ? `${comment.body.slice(0, 200)}…` : comment.body,
      badge: comment.parent_id ? "reply" : undefined,
      commentId: comment.id,
    });
  }
  return entries.sort((a, b) => new Date(b.at).getTime() - new Date(a.at).getTime());
}

// ---------------------------------------------------------------------------
// Review verdict presentation
// ---------------------------------------------------------------------------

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

export interface IdentityReferenceSources {
  task?: Task | null;
  comments?: TaskComment[];
  reviews?: ReviewRequestRecord[];
  handoffs?: TaskHandoff[];
  /** Ids of any origin; those that name no identity are left out. */
  others?: (string | null | undefined)[];
}

/**
 * Every identity id the drawer can display a name for. The drawer resolves
 * just these through the batch directory endpoint instead of downloading the
 * whole identity directory.
 */
export function referencedIdentityIds(sources: IdentityReferenceSources): string[] {
  const ids = new Set<string>();
  const add = (value?: string | null) => {
    if (value) ids.add(value);
  };
  const addAll = (values?: string[]) => {
    for (const value of values ?? []) add(value);
  };

  addAll(sources.task?.assignee_ids);
  add(sources.task?.reporter_id);
  add(sources.task?.creator_id);
  add(sources.task?.cancelled_by);
  add(sources.task?.triaged_by);

  const addComment = (comment: TaskComment) => {
    // One id that is none, like "system", makes the server refuse the whole list.
    if (comment.author_type !== "system") add(comment.author_id);
    add(comment.resolved_by);
    addAll(comment.mentions);
    for (const reply of comment.replies ?? []) addComment(reply);
  };
  for (const comment of sources.comments ?? []) addComment(comment);
  for (const review of sources.reviews ?? []) {
    add(review.reviewer_id);
    add(review.requested_by);
  }
  for (const handoff of sources.handoffs ?? []) {
    add(handoff.from_identity_id);
    add(handoff.to_identity_id);
    add(handoff.created_by);
  }
  // The server refuses the whole list for one that is no id, such as "automation".
  for (const id of sources.others ?? []) if (id && isUuidV4(id)) ids.add(id);
  return Array.from(ids).sort();
}
