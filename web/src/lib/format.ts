/**
 * Shared display formatters, and the only place that may touch `Intl` or
 * `toLocale*` for output (guarded by formatGuard.test.ts). Everything follows
 * the tenant locale from `locale.ts`, falling back to the browser's locale.
 *
 * For people only: `dateTime` attributes, form inputs, API payloads, card
 * numbers, versions and sequence numbers must stay unformatted.
 */
import { getLocale } from "./locale";

type DateInput = string | number | Date | null | undefined;

// Intl formatters are expensive to construct; reuse them across every card,
// row and notification rendered by the app. Keyed by locale and options.
const cache = new Map<string, unknown>();

function cached<T>(kind: string, options: object, create: (locale: string | undefined) => T): T {
  const locale = getLocale() ?? undefined;
  const key = `${kind}|${locale ?? ""}|${JSON.stringify(options)}`;
  let formatter = cache.get(key) as T | undefined;
  if (!formatter) {
    formatter = create(locale);
    cache.set(key, formatter);
  }
  return formatter;
}

const dateFormatter = (options: Intl.DateTimeFormatOptions) =>
  cached("date", options, (locale) => new Intl.DateTimeFormat(locale, options));

const numberFormatter = (options: Intl.NumberFormatOptions) =>
  cached("number", options, (locale) => new Intl.NumberFormat(locale, options));

const DATE: Intl.DateTimeFormatOptions = { year: "numeric", month: "numeric", day: "numeric" };
const TIME: Intl.DateTimeFormatOptions = { hour: "numeric", minute: "numeric", second: "numeric" };
const DATE_TIME: Intl.DateTimeFormatOptions = { ...DATE, ...TIME };

/** Formats an instant with explicit options; "" for a missing or invalid one. */
export function formatDateWith(value: DateInput, options: Intl.DateTimeFormatOptions): string {
  if (value === null || value === undefined || value === "") return "";
  const date = value instanceof Date ? value : new Date(value);
  return Number.isNaN(date.getTime()) ? "" : dateFormatter(options).format(date);
}

export function formatDateTime(value?: DateInput): string {
  return formatDateWith(value, DATE_TIME);
}

export function formatDate(value?: DateInput): string {
  return formatDateWith(value, DATE);
}

export function formatTime(value?: DateInput, options: Intl.DateTimeFormatOptions = TIME): string {
  return formatDateWith(value, options);
}

/**
 * Formats a calendar day ("2026-12-25", no time zone). Parsing it as an instant
 * would show the previous day west of UTC. Other strings are returned as is.
 */
export function formatDay(day: string): string {
  const match = /^(\d{4})-(\d{2})-(\d{2})$/.exec(day);
  if (!match) return day;
  return formatDate(new Date(Number(match[1]), Number(match[2]) - 1, Number(match[3])));
}

/** Formats the span between two dates, sharing the parts they have in common. */
export function formatDateRange(start: Date, end: Date, options: Intl.DateTimeFormatOptions): string {
  // formatRange is ES2021; the project's TypeScript lib is older.
  const formatter = dateFormatter(options) as Intl.DateTimeFormat & {
    formatRange(startDate: Date, endDate: Date): string;
  };
  return formatter.formatRange(start, end);
}

/** Formats a count or quantity; `fallback` stands in for a missing value. */
export function formatNumber(
  value: number | null | undefined,
  fallback = "",
  options: Intl.NumberFormatOptions = {},
): string {
  return value === null || value === undefined ? fallback : numberFormatter(options).format(value);
}

/** Formats a value on a 0-100 scale: 45 -> "45%" ("45 %" in German). */
export function formatPercent(percent: number): string {
  return numberFormatter({ style: "percent" }).format(percent / 100);
}

/** Compact duration part: 5 hours -> "5h" ("5 Min." for German minutes). */
export function formatUnit(value: number, unit: "second" | "minute" | "hour" | "day"): string {
  return numberFormatter({ style: "unit", unit, unitDisplay: "narrow" }).format(value);
}

/** A signed count ("-3 min"): what Intl returns for a locale it has no wording for. */
const SIGNED = /^[\s\u200e\u200f\u061c]*[+\-\u2212]/;

/** Relative wording, or "" when the locale only offers a signed number. */
function relative(value: number, unit: "second" | "minute" | "hour" | "day"): string {
  if (value !== 0 && isEnglish()) {
    const amount = `${formatNumber(Math.abs(value))}${unit.charAt(0)}`;
    return value < 0 ? `${amount} ago` : `in ${amount}`;
  }
  // Not "narrow": French would read "-3 j" for three days ago.
  const options: Intl.RelativeTimeFormatOptions = { style: "short", numeric: value === 0 ? "auto" : "always" };
  const text = cached("relative", options, (locale) => new Intl.RelativeTimeFormat(locale, options)).format(value, unit);
  return SIGNED.test(text) ? "" : text;
}

/** English keeps its established compact wording; other locales use Intl's. */
function isEnglish(): boolean {
  const tag = getLocale() ?? dateFormatter(DATE).resolvedOptions().locale;
  return tag.split("-")[0] === "en";
}

export function formatRelative(iso?: string | null): string {
  if (!iso) return "";
  const then = new Date(iso).getTime();
  if (Number.isNaN(then)) return "";
  const diffSeconds = Math.floor((Date.now() - then) / 1000);
  const distance = Math.abs(diffSeconds);
  const sign = diffSeconds < 0 ? 1 : -1;
  if (distance < 60) {
    if (isEnglish()) return diffSeconds < 0 ? "in a moment" : "just now";
    return relative(diffSeconds < 0 ? distance : 0, "second") || formatDateTime(iso);
  }
  if (distance < 3600) return relative(sign * Math.floor(distance / 60), "minute") || formatDateTime(iso);
  if (distance < 86400) return relative(sign * Math.floor(distance / 3600), "hour") || formatDateTime(iso);
  if (distance < 86400 * 30) return relative(sign * Math.floor(distance / 86400), "day") || formatDate(iso);
  return formatDate(iso);
}

export function initialsOf(name: string): string {
  const parts = name.trim().split(/\s+/).filter(Boolean);
  if (parts.length === 0) return "?";
  return (
    parts
      .slice(0, 2)
      .map((part) => part.charAt(0).toUpperCase())
      .join("") || "?"
  );
}

export function shortId(id?: string | null): string {
  if (!id) return "?";
  return id.length > 8 ? id.slice(0, 8) : id;
}

/** The IANA time zone of the browser. */
export function browserTimeZone(): string {
  return Intl.DateTimeFormat().resolvedOptions().timeZone || "UTC";
}
