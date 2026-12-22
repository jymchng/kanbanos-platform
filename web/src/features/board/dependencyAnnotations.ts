export type AnnotationTarget = "node" | "edge";

export interface GraphAnnotation {
  id: string;
  boardId: string;
  targetType: AnnotationTarget;
  targetId: string;
  text: string;
  createdAt: string;
  updatedAt: string;
}

type AnnotationStorage = Pick<Storage, "getItem" | "setItem">;

export function annotationStorageKey(boardId: string): string {
  return `kanbanos:graph-annotations:${boardId}`;
}

export function sanitizeAnnotations(value: unknown): GraphAnnotation[] {
  if (!Array.isArray(value)) return [];
  const out: GraphAnnotation[] = [];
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
    const createdAt = typeof raw.createdAt === "string" ? raw.createdAt : "";
    out.push({
      id: raw.id,
      boardId: raw.boardId,
      targetType: raw.targetType,
      targetId: raw.targetId,
      text,
      createdAt,
      updatedAt: typeof raw.updatedAt === "string" ? raw.updatedAt : createdAt,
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
): GraphAnnotation {
  return {
    id,
    boardId,
    targetType,
    targetId,
    text: text.trim(),
    createdAt: now,
    updatedAt: now,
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

export function annotationsFor(
  annotations: GraphAnnotation[],
  targetType: AnnotationTarget,
  targetId: string,
): GraphAnnotation[] {
  return annotations.filter((note) => note.targetType === targetType && note.targetId === targetId);
}
