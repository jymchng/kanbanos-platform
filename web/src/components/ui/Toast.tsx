import { useEffect, useRef, useState } from "react";
import { createPortal } from "react-dom";
import { cn } from "./cn";

export type ToastKind = "info" | "success" | "error";

export interface ToastAction {
  label: string;
  onClick: () => void;
  disabled?: boolean;
}

export interface ToastProps {
  message: string;
  kind?: ToastKind;
  onDismiss: () => void;
  durationMs?: number;
  /** Buttons after the message; the countdown pauses while one has focus. */
  actions?: ToastAction[];
}

const kindClasses: Record<ToastKind, string> = {
  info: "border-slate-700 bg-slate-900/95 text-slate-200",
  success: "border-emerald-700/60 bg-emerald-950/95 text-emerald-200",
  error: "border-red-800/70 bg-red-950/95 text-red-200",
};

/** Small transient notification; errors are announced assertively. */
export function Toast({ message, kind = "info", onDismiss, durationMs = 6000, actions = [] }: ToastProps) {
  const dismissRef = useRef(onDismiss);
  const remainingRef = useRef(durationMs);
  const [paused, setPaused] = useState(false);

  useEffect(() => {
    dismissRef.current = onDismiss;
  }, [onDismiss]);

  // A new message restarts the countdown.
  useEffect(() => {
    remainingRef.current = durationMs;
  }, [durationMs, message]);

  // Pause while hovered or focused (WCAG 2.2.1): the cleanup banks the time
  // left, and resuming schedules exactly that remainder.
  useEffect(() => {
    if (paused) return;
    const startedAt = Date.now();
    const timer = window.setTimeout(() => dismissRef.current(), remainingRef.current);
    return () => {
      window.clearTimeout(timer);
      remainingRef.current = Math.max(0, remainingRef.current - (Date.now() - startedAt));
    };
  }, [paused, durationMs, message]);

  return createPortal(
    <div
      role={kind === "error" ? "alert" : "status"}
      aria-live={kind === "error" ? "assertive" : "polite"}
      onMouseEnter={() => setPaused(true)}
      onMouseLeave={() => setPaused(false)}
      onFocus={() => setPaused(true)}
      onBlur={() => setPaused(false)}
      className={cn(
        "fixed bottom-4 left-4 right-4 z-[60] flex items-start gap-3 rounded-lg border px-3 py-2.5 text-xs shadow-xl sm:left-auto sm:max-w-sm",
        kindClasses[kind],
      )}
    >
      <div className="min-w-0 flex-1">
        <span className="block break-words">{message}</span>
        {actions.length > 0 ? (
          <div className="mt-1.5 flex flex-wrap gap-2">
            {actions.map((action) => (
              <button
                key={action.label}
                type="button"
                onClick={action.onClick}
                disabled={action.disabled}
                className="min-h-6 rounded border border-current px-2 py-0.5 font-medium hover:bg-white/10 disabled:opacity-60"
              >
                {action.label}
              </button>
            ))}
          </div>
        ) : null}
      </div>
      <button
        type="button"
        onClick={onDismiss}
        aria-label="Dismiss notification"
        className="rounded p-0.5 hover:bg-white/10"
      >
        <svg viewBox="0 0 20 20" fill="none" stroke="currentColor" strokeWidth="1.5" className="h-3.5 w-3.5">
          <path d="M5 5l10 10M15 5L5 15" strokeLinecap="round" />
        </svg>
      </button>
    </div>,
    document.body,
  );
}
