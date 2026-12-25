import { formatDateTime, formatUnit } from "@/lib/format";

// Card aging: how long a card has been in its current workflow state. The
// thresholds are user preferences, persisted per board in this browser.

export type AgingBucket = "fresh" | "warn" | "stale" | "critical";

export interface AgingThresholds {
  warnHours: number;
  staleHours: number;
  criticalHours: number;
}

export const DEFAULT_AGING_THRESHOLDS: AgingThresholds = {
  warnHours: 24,
  staleHours: 72,
  criticalHours: 168,
};

export const AGING_WARN_OPTIONS = [12, 24, 48] as const;

const AGING_KEY_PREFIX = "kanbanos_board_aging:";

function agingKey(boardId: string): string {
  return `${AGING_KEY_PREFIX}${boardId}`;
}

function positive(value: unknown, fallback: number): number {
  return typeof value === "number" && Number.isFinite(value) && value > 0 ? value : fallback;
}

export function readAgingThresholds(boardId: string): AgingThresholds {
  if (!boardId || typeof window === "undefined") return DEFAULT_AGING_THRESHOLDS;
  try {
    const raw = window.localStorage.getItem(agingKey(boardId));
    if (!raw) return DEFAULT_AGING_THRESHOLDS;
    const parsed = JSON.parse(raw) as Partial<AgingThresholds>;
    const warnHours = positive(parsed.warnHours, DEFAULT_AGING_THRESHOLDS.warnHours);
    const staleHours = Math.max(warnHours, positive(parsed.staleHours, warnHours * 3));
    const criticalHours = Math.max(staleHours, positive(parsed.criticalHours, warnHours * 7));
    return { warnHours, staleHours, criticalHours };
  } catch {
    return DEFAULT_AGING_THRESHOLDS;
  }
}

export function writeAgingThresholds(boardId: string, thresholds: AgingThresholds): void {
  if (!boardId || typeof window === "undefined") return;
  try {
    window.localStorage.setItem(agingKey(boardId), JSON.stringify(thresholds));
  } catch {
    // storage unavailable; the choice lasts for this session only
  }
}

/** Thresholds derived from the single "warn after" setting shown in the UI. */
export function agingPreset(warnHours: number): AgingThresholds {
  return { warnHours, staleHours: warnHours * 3, criticalHours: warnHours * 7 };
}

export function agingBucket(
  enteredAt: string | null | undefined,
  now: number,
  thresholds: AgingThresholds = DEFAULT_AGING_THRESHOLDS,
): AgingBucket | null {
  if (!enteredAt) return null;
  const since = new Date(enteredAt).getTime();
  if (Number.isNaN(since)) return null;
  const hours = Math.max(0, now - since) / 3_600_000;
  if (hours >= thresholds.criticalHours) return "critical";
  if (hours >= thresholds.staleHours) return "stale";
  if (hours >= thresholds.warnHours) return "warn";
  return "fresh";
}

/** Compact label for a badge: 45m, 5h, 2d. */
export function formatAge(ms: number): string {
  const minutes = Math.max(0, Math.floor(ms / 60_000));
  if (minutes < 60) return formatUnit(minutes, "minute");
  const hours = Math.floor(minutes / 60);
  if (hours < 24) return formatUnit(hours, "hour");
  return formatUnit(Math.floor(hours / 24), "day");
}

/** Full age for a tooltip: 2d 3h, or 45m. */
export function formatAgeLong(ms: number): string {
  const minutes = Math.max(0, Math.floor(ms / 60_000));
  const days = Math.floor(minutes / 1440);
  const hours = Math.floor((minutes % 1440) / 60);
  if (days > 0) {
    const dayLabel = formatUnit(days, "day");
    return hours > 0 ? `${dayLabel} ${formatUnit(hours, "hour")}` : dayLabel;
  }
  if (hours > 0) return `${formatUnit(hours, "hour")} ${formatUnit(minutes % 60, "minute")}`;
  return formatUnit(minutes, "minute");
}

export interface AgingInfo {
  bucket: AgingBucket;
  label: string;
  tooltip: string;
  ms: number;
}

export function agingInfo(
  enteredAt: string | null | undefined,
  now: number,
  stateKey: string,
  thresholds: AgingThresholds = DEFAULT_AGING_THRESHOLDS,
): AgingInfo | null {
  const bucket = agingBucket(enteredAt, now, thresholds);
  if (!bucket || !enteredAt) return null;
  const ms = Math.max(0, now - new Date(enteredAt).getTime());
  const since = formatDateTime(enteredAt);
  return {
    bucket,
    label: formatAge(ms),
    tooltip: `In ${stateKey} for ${formatAgeLong(ms)} (since ${since})`,
    ms,
  };
}
