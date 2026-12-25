import { formatUnit } from "@/lib/format";

/** Formats a duration in seconds for the analytics tables. */
export function formatDuration(seconds: number | undefined | null): string {
  if (seconds === undefined || seconds === null || !Number.isFinite(seconds)) return "–";
  const total = Math.max(0, Math.round(seconds));
  if (total < 60) return formatUnit(total, "second");
  const minutes = Math.floor(total / 60);
  if (minutes < 60) return formatUnit(minutes, "minute");
  const hours = Math.floor(minutes / 60);
  if (hours < 24) return `${formatUnit(hours, "hour")} ${formatUnit(minutes % 60, "minute")}`;
  const days = Math.floor(hours / 24);
  return `${formatUnit(days, "day")} ${formatUnit(hours % 24, "hour")}`;
}

/** Default analytics window: the last 30 days, as YYYY-MM-DD (UTC). */
export function defaultRange(now: Date = new Date()): { from: string; to: string } {
  const to = now.toISOString().slice(0, 10);
  const start = new Date(Date.UTC(now.getUTCFullYear(), now.getUTCMonth(), now.getUTCDate()));
  start.setUTCDate(start.getUTCDate() - 29);
  return { from: start.toISOString().slice(0, 10), to };
}
