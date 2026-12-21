import { useEffect, useRef } from "react";
import { createPortal } from "react-dom";
import { cn } from "./cn";

export type ToastKind = "info" | "success" | "error";

export interface ToastProps {
  message: string;
  kind?: ToastKind;
  onDismiss: () => void;
  durationMs?: number;
}

const kindClasses: Record<ToastKind, string> = {
  info: "border-slate-700 bg-slate-900/95 text-slate-200",
  success: "border-emerald-700/60 bg-emerald-950/95 text-emerald-200",
  error: "border-red-800/70 bg-red-950/95 text-red-200",
};

/** Small transient notification; errors are announced assertively. */
export function Toast({ message, kind = "info", onDismiss, durationMs = 6000 }: ToastProps) {
  const dismissRef = useRef(onDismiss);

  useEffect(() => {
    dismissRef.current = onDismiss;
  }, [onDismiss]);

  useEffect(() => {
    const timer = window.setTimeout(() => dismissRef.current(), durationMs);
    return () => window.clearTimeout(timer);
  }, [durationMs, message]);

  return createPortal(
    <div
      role={kind === "error" ? "alert" : "status"}
      aria-live={kind === "error" ? "assertive" : "polite"}
      className={cn(
        "fixed bottom-4 right-4 z-[60] flex max-w-sm items-start gap-3 rounded-lg border px-3 py-2.5 text-xs shadow-xl",
        kindClasses[kind],
      )}
    >
      <span className="flex-1">{message}</span>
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
