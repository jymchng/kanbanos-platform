// Date helpers for the board calendar view. Due dates arrive as UTC instants;
// they are grouped and rendered by the local calendar day they fall on. All
// arithmetic uses the local timezone so DST and month lengths stay correct.

export function startOfDay(date: Date): Date {
  return new Date(date.getFullYear(), date.getMonth(), date.getDate());
}

export function addDays(date: Date, days: number): Date {
  return new Date(
    date.getFullYear(),
    date.getMonth(),
    date.getDate() + days,
    date.getHours(),
    date.getMinutes(),
  );
}

export function daysInMonth(year: number, month: number): number {
  return new Date(year, month + 1, 0).getDate();
}

export function addMonths(date: Date, months: number): Date {
  const first = new Date(date.getFullYear(), date.getMonth() + months, 1);
  const day = Math.min(date.getDate(), daysInMonth(first.getFullYear(), first.getMonth()));
  return new Date(first.getFullYear(), first.getMonth(), day, date.getHours(), date.getMinutes());
}

/** Monday-first week start, matching the weekday header in the calendar. */
export function startOfWeek(date: Date): Date {
  const day = startOfDay(date);
  const offset = (day.getDay() + 6) % 7;
  return addDays(day, -offset);
}

/** Six weeks of days covering the anchor month (always 42 cells). */
export function monthMatrix(anchor: Date): Date[] {
  const first = startOfWeek(new Date(anchor.getFullYear(), anchor.getMonth(), 1));
  return Array.from({ length: 42 }, (_, index) => addDays(first, index));
}

export function weekDays(anchor: Date): Date[] {
  const first = startOfWeek(anchor);
  return Array.from({ length: 7 }, (_, index) => addDays(first, index));
}

/** Stable local-day key, e.g. 2026-12-21. */
export function dayKey(date: Date): string {
  const year = date.getFullYear();
  const month = String(date.getMonth() + 1).padStart(2, "0");
  const day = String(date.getDate()).padStart(2, "0");
  return `${year}-${month}-${day}`;
}

export function parseDayKey(value?: string | null): Date | null {
  if (!value) return null;
  const match = /^(\d{4})-(\d{2})-(\d{2})$/.exec(value);
  if (!match) return null;
  const date = new Date(Number(match[1]), Number(match[2]) - 1, Number(match[3]));
  return Number.isNaN(date.getTime()) ? null : date;
}

export function parseDueDate(value?: string | null): Date | null {
  if (!value) return null;
  // Defensive: a date-only value is a calendar date, not UTC midnight.
  if (/^\d{4}-\d{2}-\d{2}$/.test(value)) return parseDayKey(value);
  const date = new Date(value);
  return Number.isNaN(date.getTime()) ? null : date;
}

export function isSameDay(a: Date, b: Date): boolean {
  return dayKey(a) === dayKey(b);
}

export function isOverdue(value: Date, now: Date = new Date()): boolean {
  return startOfDay(value).getTime() < startOfDay(now).getTime();
}

export function formatMonthTitle(anchor: Date): string {
  return anchor.toLocaleDateString(undefined, { month: "long", year: "numeric" });
}

export function formatWeekTitle(anchor: Date): string {
  const days = weekDays(anchor);
  const start = days[0];
  const end = days[6];
  const sameMonth = start.getMonth() === end.getMonth();
  const startLabel = start.toLocaleDateString(undefined, { month: "short", day: "numeric" });
  const endLabel = end.toLocaleDateString(
    undefined,
    sameMonth ? { day: "numeric", year: "numeric" } : { month: "short", day: "numeric", year: "numeric" },
  );
  return `${startLabel} – ${endLabel}`;
}

export function formatDayLong(date: Date): string {
  return date.toLocaleDateString(undefined, {
    weekday: "long",
    month: "long",
    day: "numeric",
    year: "numeric",
  });
}

export function formatDueDate(value?: string | null): string {
  const date = parseDueDate(value);
  return date ? date.toLocaleDateString() : "";
}

/**
 * Builds the ISO instant for rescheduling a task to `day`, keeping the time of
 * day of its previous due date (or 09:00 local when it had none).
 */
export function combineDueDate(day: Date, existing: Date | null): string {
  const time = existing ?? new Date(day.getFullYear(), day.getMonth(), day.getDate(), 9, 0);
  return new Date(
    day.getFullYear(),
    day.getMonth(),
    day.getDate(),
    time.getHours(),
    time.getMinutes(),
  ).toISOString();
}

/** Groups cards by local due day, sorted by due time and then card number. */
export function groupCardsByDay<T extends { due_date?: string | null; number: number }>(
  cards: T[],
): Map<string, T[]> {
  const grouped = new Map<string, T[]>();
  for (const card of cards) {
    const due = parseDueDate(card.due_date);
    if (!due) continue;
    const key = dayKey(due);
    const bucket = grouped.get(key);
    if (bucket) bucket.push(card);
    else grouped.set(key, [card]);
  }
  for (const bucket of grouped.values()) {
    bucket.sort((a, b) => {
      const timeA = parseDueDate(a.due_date)?.getTime() ?? 0;
      const timeB = parseDueDate(b.due_date)?.getTime() ?? 0;
      return timeA - timeB || a.number - b.number;
    });
  }
  return grouped;
}

/** Locale-aware Monday-first weekday labels for the header row. */
export function weekdayLabels(): string[] {
  // 2024-01-01 was a Monday; only the weekday name is used.
  return Array.from({ length: 7 }, (_, index) =>
    new Date(2024, 0, 1 + index).toLocaleDateString(undefined, { weekday: "short" }),
  );
}

export function chunk<T>(items: T[], size: number): T[][] {
  const rows: T[][] = [];
  for (let index = 0; index < items.length; index += size) rows.push(items.slice(index, index + size));
  return rows;
}
