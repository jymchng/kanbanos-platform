export type NoteToken =
  | { kind: "text"; text: string }
  | { kind: "mention"; raw: string; username: string }
  | { kind: "card"; raw: string; number: number };

export interface MentionTarget {
  id: string;
  username: string;
  displayName: string;
}

export interface CardTarget {
  id: string;
  number: number;
  title?: string;
}

const TOKEN = /(@[A-Za-z0-9._-]+|#\d+)/g;

/** Splits a note into plain text, @username mentions and #card links. */
export function parseNoteTokens(text: string): NoteToken[] {
  const out: NoteToken[] = [];
  let last = 0;
  for (const match of text.matchAll(TOKEN)) {
    const index = match.index ?? 0;
    if (index > last) out.push({ kind: "text", text: text.slice(last, index) });
    const raw = match[0];
    if (raw.startsWith("@")) {
      out.push({ kind: "mention", raw, username: raw.slice(1) });
    } else {
      out.push({ kind: "card", raw, number: Number(raw.slice(1)) });
    }
    last = index + raw.length;
  }
  if (last < text.length) out.push({ kind: "text", text: text.slice(last) });
  return out;
}

/** The trailing @query being typed, or null when no mention is open. */
export function activeMentionQuery(text: string): string | null {
  const match = /(?:^|\s)@([A-Za-z0-9._-]*)$/.exec(text);
  return match ? match[1] : null;
}

/** Replaces the trailing @query with a complete mention. */
export function completeMention(text: string, username: string): string {
  return text.replace(/(^|\s)@([A-Za-z0-9._-]*)$/, `$1@${username} `);
}
