import { formatNumber } from "@/lib/format";

// WIP warning thresholds. The server owns the hard limit; this decides when
// the board turns a column amber (approaching) or red (breached).

export type WipState = "none" | "ok" | "warning" | "breach";

export interface WipThresholds {
  /** Fraction of the limit that turns the column amber. */
  warnRatio: number;
  /** Fraction of the limit that counts as breached. */
  breachRatio: number;
}

export const DEFAULT_WIP_THRESHOLDS: WipThresholds = { warnRatio: 0.8, breachRatio: 1 };

export const WIP_WARN_OPTIONS = [0.8, 0.9, 1] as const;

const WIP_KEY_PREFIX = "kanbanos_board_wip:";

function wipKey(boardId: string): string {
  return `${WIP_KEY_PREFIX}${boardId}`;
}

function ratio(value: unknown, fallback: number): number {
  return typeof value === "number" && Number.isFinite(value) && value > 0 ? value : fallback;
}

export function readWipThresholds(boardId: string): WipThresholds {
  if (!boardId || typeof window === "undefined") return DEFAULT_WIP_THRESHOLDS;
  try {
    const raw = window.localStorage.getItem(wipKey(boardId));
    if (!raw) return DEFAULT_WIP_THRESHOLDS;
    const parsed = JSON.parse(raw) as Partial<WipThresholds>;
    const warnRatio = Math.min(1, ratio(parsed.warnRatio, DEFAULT_WIP_THRESHOLDS.warnRatio));
    const breachRatio = Math.max(warnRatio, ratio(parsed.breachRatio, DEFAULT_WIP_THRESHOLDS.breachRatio));
    return { warnRatio, breachRatio };
  } catch {
    return DEFAULT_WIP_THRESHOLDS;
  }
}

export function writeWipThresholds(boardId: string, thresholds: WipThresholds): void {
  if (!boardId || typeof window === "undefined") return;
  try {
    window.localStorage.setItem(wipKey(boardId), JSON.stringify(thresholds));
  } catch {
    // storage unavailable; the choice lasts for this session only
  }
}

export function wipState(
  usage: number,
  limit: number | null | undefined,
  thresholds: WipThresholds = DEFAULT_WIP_THRESHOLDS,
): WipState {
  if (limit === null || limit === undefined || limit <= 0) return "none";
  const ratioUsed = usage / limit;
  if (ratioUsed >= thresholds.breachRatio) return "breach";
  if (ratioUsed >= thresholds.warnRatio) return "warning";
  return "ok";
}

export function wipLabel(usage: number, limit: number | null | undefined, state: WipState): string {
  if (state === "none" || limit === null || limit === undefined) return "";
  const suffix = state === "breach" ? " · breached" : state === "warning" ? " · near limit" : "";
  return `WIP ${formatNumber(usage)}/${formatNumber(limit)}${suffix}`;
}
