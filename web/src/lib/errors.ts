// The one place that reads the server's errors: the reason, the code and the
// request field they are about. errors.test.ts keeps copies out of the pages.

export class ApiError extends Error {
  readonly code: string;
  readonly status: number;
  readonly details?: unknown;

  constructor(message: string, code: string, status: number, details?: unknown) {
    super(message);
    this.name = "ApiError";
    this.code = code;
    this.status = status;
    this.details = details;
  }
}

interface ErrorEnvelope {
  error?: { code?: string; message?: string; details?: unknown };
}

/** The server wraps errors like any other payload: `{data: {error: {...}}}`. */
export function toApiError(status: number, payload: unknown): ApiError {
  const envelope = payload as ({ data?: ErrorEnvelope | null } & ErrorEnvelope) | null;
  const err = envelope?.data?.error ?? envelope?.error;
  return new ApiError(
    err?.message ?? `Request failed (${status})`,
    err?.code ?? "internal_error",
    status,
    err?.details,
  );
}

/** The reason to show; `fallback` is for failures that carry no text. */
export function errText(e: unknown, fallback?: string): string {
  const message = e && typeof e === "object" && "message" in e ? e.message : e;
  if (typeof message === "string" && message.trim()) return message;
  return fallback ?? String(message);
}

/** The reason followed by the server's error code. */
export function errTextWithCode(e: unknown, fallback: string): string {
  return e instanceof ApiError ? `${e.message} (${e.code})` : errText(e, fallback);
}

/** The request field the server's error is about, e.g. "name" or "columns[2].key". */
export function errField(e: unknown): string | null {
  const field = e instanceof ApiError ? (e.details as { field?: unknown } | null | undefined)?.field : null;
  return typeof field === "string" ? field : null;
}
