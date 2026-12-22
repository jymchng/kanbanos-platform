// Pure presentation helpers for the handoff timeline. The API already returns
// the structured record, so these only shape it for display and validate the
// record-handoff form.

import type { CreateHandoffInput, TaskHandoff } from "@/lib/api";

/**
 * Newest first: the latest baton pass is what the receiver needs first. Ties
 * break by id so the order stays stable across refetches.
 */
export function sortHandoffs(handoffs: TaskHandoff[]): TaskHandoff[] {
  return [...handoffs].sort(
    (a, b) =>
      new Date(b.created_at).getTime() - new Date(a.created_at).getTime() || a.id.localeCompare(b.id),
  );
}

/**
 * Only http(s) artifact links become anchors. PR references, file paths and
 * anything else stay plain text so a handoff can never inject a `javascript:`
 * URL into the drawer.
 */
export function isExternalLink(value: string): boolean {
  return /^https?:\/\/\S+$/i.test(value.trim());
}

/**
 * One side of a handoff: the identity name when known, plus the role. Falls
 * back to whichever part exists so an unresolved identity never hides the role.
 */
export function handoffParty(
  role?: string,
  identityId?: string,
  nameOf?: (id: string) => string,
): string {
  const name = identityId ? (nameOf ? nameOf(identityId) : identityId) : "";
  if (name && role) return `${name} · ${role}`;
  return name || role || "Unknown";
}

/** Splits a textarea value into trimmed, non-empty lines (decisions, links, questions). */
export function parseLines(value: string): string[] {
  return value
    .split(/\r?\n/)
    .map((line) => line.trim())
    .filter((line) => line.length > 0);
}

export interface HandoffDraft {
  fromRole: string;
  toRole: string;
  summary: string;
  decisions: string;
  artifactLinks: string;
  openQuestions: string;
}

export function emptyHandoffDraft(): HandoffDraft {
  return { fromRole: "", toRole: "", summary: "", decisions: "", artifactLinks: "", openQuestions: "" };
}

/** Returns the blocking error for the draft, or null when it can be submitted. */
export function validateHandoffDraft(draft: HandoffDraft): string | null {
  const summary = draft.summary.trim();
  if (!summary) return "A summary is required.";
  if (summary.length > 5000) return "The summary must be at most 5000 characters.";
  return null;
}

/** Maps a validated draft to the POST body; blank optional fields are omitted. */
export function handoffDraftToInput(draft: HandoffDraft): CreateHandoffInput {
  const decisions = parseLines(draft.decisions);
  const artifactLinks = parseLines(draft.artifactLinks);
  const openQuestions = parseLines(draft.openQuestions);
  return {
    from_role: draft.fromRole.trim() || undefined,
    to_role: draft.toRole.trim() || undefined,
    summary: draft.summary.trim(),
    decisions: decisions.length > 0 ? decisions : undefined,
    artifact_links: artifactLinks.length > 0 ? artifactLinks : undefined,
    open_questions: openQuestions.length > 0 ? openQuestions : undefined,
  };
}

/** Short label for where a handoff came from. */
export function handoffSourceLabel(source?: string): string {
  if (source === "delegation") return "agent delegation";
  if (source === "manual") return "manual note";
  return source || "handoff";
}
