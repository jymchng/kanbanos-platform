export type AnnotationTarget = "node" | "edge";

export interface GraphAnnotationReply {
  id: string;
  text: string;
  authorId: string;
  authorName: string;
  createdAt: string;
}

export interface GraphAnnotation {
  id: string;
  boardId: string;
  targetType: AnnotationTarget;
  targetId: string;
  text: string;
  authorId: string;
  authorName: string;
  createdAt: string;
  updatedAt: string;
  /** A resolved thread is hidden from the notes list unless show-resolved is on. */
  resolved: boolean;
  resolvedAt: string;
  replies: GraphAnnotationReply[];
}

type AnnotationStorage = Pick<Storage, "getItem" | "setItem">;

export function annotationStorageKey(boardId: string): string {
  return `kanbanos:graph-annotations:${boardId}`;
}

function sanitizeReplies(value: unknown): GraphAnnotationReply[] {
  if (!Array.isArray(value)) return [];
  const out: GraphAnnotationReply[] = [];
  const seen = new Set<string>();
  for (const entry of value) {
    if (!entry || typeof entry !== "object") continue;
    const raw = entry as Record<string, unknown>;
    const text = typeof raw.text === "string" ? raw.text.trim() : "";
    if (typeof raw.id !== "string" || !raw.id || !text || seen.has(raw.id)) continue;
    seen.add(raw.id);
    const createdAt = typeof raw.createdAt === "string" ? raw.createdAt : "";
    out.push({
      id: raw.id,
      text,
      authorId: typeof raw.authorId === "string" ? raw.authorId : "",
      authorName: typeof raw.authorName === "string" ? raw.authorName : "",
      createdAt,
    });
  }
  return out;
}

export function sanitizeAnnotations(value: unknown): GraphAnnotation[] {
  if (!Array.isArray(value)) return [];
  const out: GraphAnnotation[] = [];
  const seen = new Set<string>();
  for (const entry of value) {
    if (!entry || typeof entry !== "object") continue;
    const raw = entry as Record<string, unknown>;
    const text = typeof raw.text === "string" ? raw.text.trim() : "";
    if (
      typeof raw.id !== "string" || !raw.id ||
      typeof raw.boardId !== "string" || !raw.boardId ||
      (raw.targetType !== "node" && raw.targetType !== "edge") ||
      typeof raw.targetId !== "string" || !raw.targetId ||
      !text
    ) {
      continue;
    }
    if (seen.has(raw.id)) continue;
    seen.add(raw.id);
    const createdAt = typeof raw.createdAt === "string" ? raw.createdAt : "";
    out.push({
      id: raw.id,
      boardId: raw.boardId,
      targetType: raw.targetType,
      targetId: raw.targetId,
      text,
      authorId: typeof raw.authorId === "string" ? raw.authorId : "",
      authorName: typeof raw.authorName === "string" ? raw.authorName : "",
      createdAt,
      updatedAt: typeof raw.updatedAt === "string" ? raw.updatedAt : createdAt,
      resolved: raw.resolved === true,
      resolvedAt: typeof raw.resolvedAt === "string" ? raw.resolvedAt : "",
      replies: sanitizeReplies(raw.replies),
    });
  }
  return out;
}

export function loadGraphAnnotations(boardId: string, storage?: AnnotationStorage): GraphAnnotation[] {
  const target = storage ?? (typeof localStorage === "undefined" ? undefined : localStorage);
  if (!boardId || !target) return [];
  try {
    return sanitizeAnnotations(JSON.parse(target.getItem(annotationStorageKey(boardId)) ?? "[]"));
  } catch {
    return [];
  }
}

export function persistGraphAnnotations(
  boardId: string,
  annotations: GraphAnnotation[],
  storage?: AnnotationStorage,
): void {
  const target = storage ?? (typeof localStorage === "undefined" ? undefined : localStorage);
  if (!boardId || !target) return;
  target.setItem(annotationStorageKey(boardId), JSON.stringify(annotations));
}

export function createGraphAnnotation(
  boardId: string,
  targetType: AnnotationTarget,
  targetId: string,
  text: string,
  now = new Date().toISOString(),
  id = `note-${Date.now()}-${Math.random().toString(36).slice(2, 8)}`,
  authorId = "",
  authorName = "",
): GraphAnnotation {
  return {
    id,
    boardId,
    targetType,
    targetId,
    text: text.trim(),
    authorId,
    authorName,
    createdAt: now,
    updatedAt: now,
    resolved: false,
    resolvedAt: "",
    replies: [],
  };
}

export function updateGraphAnnotation(
  annotations: GraphAnnotation[],
  id: string,
  text: string,
  now = new Date().toISOString(),
): GraphAnnotation[] {
  const trimmed = text.trim();
  if (!trimmed) return annotations;
  return annotations.map((note) => (note.id === id ? { ...note, text: trimmed, updatedAt: now } : note));
}

export function deleteGraphAnnotation(annotations: GraphAnnotation[], id: string): GraphAnnotation[] {
  return annotations.filter((note) => note.id !== id);
}

export function createGraphReply(
  text: string,
  now = new Date().toISOString(),
  id = `reply-${Date.now()}-${Math.random().toString(36).slice(2, 8)}`,
  authorId = "",
  authorName = "",
): GraphAnnotationReply {
  return { id, text: text.trim(), authorId, authorName, createdAt: now };
}

export function addGraphReply(
  annotations: GraphAnnotation[],
  noteId: string,
  reply: GraphAnnotationReply,
  now = new Date().toISOString(),
): GraphAnnotation[] {
  if (!reply.text.trim()) return annotations;
  return annotations.map((note) =>
    note.id === noteId ? { ...note, replies: [...note.replies, reply], updatedAt: now } : note,
  );
}

export function updateGraphReply(
  annotations: GraphAnnotation[],
  noteId: string,
  replyId: string,
  text: string,
  now = new Date().toISOString(),
): GraphAnnotation[] {
  const trimmed = text.trim();
  if (!trimmed) return annotations;
  return annotations.map((note) =>
    note.id === noteId
      ? {
          ...note,
          updatedAt: now,
          replies: note.replies.map((reply) => (reply.id === replyId ? { ...reply, text: trimmed } : reply)),
        }
      : note,
  );
}

export function deleteGraphReply(
  annotations: GraphAnnotation[],
  noteId: string,
  replyId: string,
  now = new Date().toISOString(),
): GraphAnnotation[] {
  return annotations.map((note) =>
    note.id === noteId
      ? { ...note, updatedAt: now, replies: note.replies.filter((reply) => reply.id !== replyId) }
      : note,
  );
}

export function setGraphAnnotationResolved(
  annotations: GraphAnnotation[],
  noteId: string,
  resolved: boolean,
  now = new Date().toISOString(),
): GraphAnnotation[] {
  return annotations.map((note) =>
    note.id === noteId ? { ...note, resolved, resolvedAt: resolved ? now : "", updatedAt: now } : note,
  );
}

export function replyCount(note: GraphAnnotation): number {
  return note.replies.length;
}

/** Drops resolved threads unless the caller asked to see them. */
export function visibleAnnotationThreads(
  annotations: GraphAnnotation[],
  includeResolved: boolean,
): GraphAnnotation[] {
  return includeResolved ? annotations : annotations.filter((note) => !note.resolved);
}

export function annotationsFor(
  annotations: GraphAnnotation[],
  targetType: AnnotationTarget,
  targetId: string,
): GraphAnnotation[] {
  return annotations.filter((note) => note.targetType === targetType && note.targetId === targetId);
}

export interface AnnotationFilters {
  search: string;
  authorId: string;
  /** Inclusive ISO date (YYYY-MM-DD); empty means any date. */
  since: string;
  targetType: "" | AnnotationTarget;
  /** Resolved threads are hidden unless this is on. */
  includeResolved: boolean;
}

export function emptyAnnotationFilters(): AnnotationFilters {
  return { search: "", authorId: "", since: "", targetType: "", includeResolved: false };
}

export function filterAnnotations(annotations: GraphAnnotation[], filters: AnnotationFilters): GraphAnnotation[] {
  const query = filters.search.trim().toLowerCase();
  return visibleAnnotationThreads(annotations, filters.includeResolved).filter((note) => {
    if (query && !note.text.toLowerCase().includes(query)) return false;
    if (filters.authorId && note.authorId !== filters.authorId) return false;
    if (filters.since && note.createdAt.slice(0, 10) < filters.since) return false;
    if (filters.targetType && note.targetType !== filters.targetType) return false;
    return true;
  });
}

/** Unique authors present in the notes, in display order. */
export function annotationAuthors(annotations: GraphAnnotation[]): Array<{ id: string; name: string }> {
  const byId = new Map<string, string>();
  for (const note of annotations) {
    if (!note.authorId) continue;
    byId.set(note.authorId, note.authorName || note.authorId);
  }
  return [...byId.entries()]
    .map(([id, name]) => ({ id, name }))
    .sort((a, b) => a.name.localeCompare(b.name));
}
