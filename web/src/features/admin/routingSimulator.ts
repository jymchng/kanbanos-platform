// Pure helpers for the admin alert-routing simulator.

export interface SimulatedTask {
  priority: string;
  typeKey: string;
  assigneeIds: string[];
  boardId: string;
}

/** Cross product used by the matrix view, capped to keep it readable. */
export function matrixTasks(priorities: string[], typeKeys: string[], limit = 36): SimulatedTask[] {
  const out: SimulatedTask[] = [];
  for (const priority of priorities) {
    for (const typeKey of typeKeys) {
      if (out.length >= limit) return out;
      out.push({ priority, typeKey, assigneeIds: [], boardId: "" });
    }
  }
  return out;
}

/** Splits a comma-separated input, dropping blanks and duplicates. */
export function splitList(value: string): string[] {
  const seen = new Set<string>();
  const out: string[] = [];
  for (const part of value.split(",")) {
    const item = part.trim();
    if (!item || seen.has(item)) continue;
    seen.add(item);
    out.push(item);
  }
  return out;
}

/** Compact display of a recipient list. */
export function shortRecipients(recipients: string[]): string {
  if (recipients.length === 0) return "no recipients";
  if (recipients.length === 1) return recipients[0].slice(0, 8);
  return `${recipients[0].slice(0, 8)} +${recipients.length - 1}`;
}
