import React, { createContext, useCallback, useContext, useEffect, useMemo, useRef, useState } from "react";
import { cn } from "@/components/ui/cn";
import { RATE_LIMIT_EVENT, type RateLimitNotice } from "@/lib/rateLimit";
import { formatUnit } from "@/lib/format";

export type ToastVariant = "success" | "error" | "info";

export interface ToastInput {
  title: string;
  description?: string;
  variant?: ToastVariant;
}

interface ToastItem extends ToastInput {
  id: number;
  variant: ToastVariant;
}

interface ToastContextValue {
  pushToast: (toast: ToastInput) => void;
}

const ToastContext = createContext<ToastContextValue | null>(null);

const variantClasses: Record<ToastVariant, string> = {
  success: "border-emerald-800/70 bg-emerald-950/90 text-emerald-100",
  error: "border-red-900/70 bg-red-950/90 text-red-100",
  info: "border-slate-700 bg-slate-900/95 text-slate-100",
};

const variantAccent: Record<ToastVariant, string> = {
  success: "bg-emerald-400",
  error: "bg-red-400",
  info: "bg-indigo-400",
};

export function ToastProvider({ children }: { children: React.ReactNode }) {
  const [toasts, setToasts] = useState<ToastItem[]>([]);
  const nextId = useRef(1);
  const timers = useRef<Map<number, ReturnType<typeof setTimeout>>>(new Map());

  const dismiss = useCallback((id: number) => {
    setToasts((current) => current.filter((toast) => toast.id !== id));
    const timer = timers.current.get(id);
    if (timer) {
      clearTimeout(timer);
      timers.current.delete(id);
    }
  }, []);

  const pushToast = useCallback(
    (toast: ToastInput) => {
      const id = nextId.current++;
      const item: ToastItem = { ...toast, id, variant: toast.variant ?? "info" };
      setToasts((current) => [...current.slice(-3), item]);
      timers.current.set(
        id,
        setTimeout(() => dismiss(id), 5000),
      );
    },
    [dismiss],
  );

  useEffect(() => {
    const pending = timers.current;
    return () => {
      for (const timer of pending.values()) clearTimeout(timer);
      pending.clear();
    };
  }, []);

  // The API client is not a React component: it publishes rate-limit notices
  // as window events and the toast layer turns them into a visible message.
  useEffect(() => {
    const onRateLimit = (event: Event) => {
      const detail = (event as CustomEvent<RateLimitNotice>).detail;
      if (!detail) return;
      const seconds = Math.max(1, Math.ceil(detail.retryAfterMs / 1000));
      pushToast({
        title: "Rate limited by the server",
        description: detail.retried
          ? `Retrying in ${formatUnit(seconds, "second")}…`
          : `Please wait ${formatUnit(seconds, "second")} before trying again.`,
        variant: "info",
      });
    };
    window.addEventListener(RATE_LIMIT_EVENT, onRateLimit);
    return () => window.removeEventListener(RATE_LIMIT_EVENT, onRateLimit);
  }, [pushToast]);

  const value = useMemo(() => ({ pushToast }), [pushToast]);

  return (
    <ToastContext.Provider value={value}>
      {children}
      <div
        aria-live="polite"
        aria-atomic="false"
        className="pointer-events-none fixed bottom-4 left-4 right-4 z-[60] flex flex-col gap-2 sm:left-auto sm:w-96"
      >
        {toasts.map((toast) => (
          <div
            key={toast.id}
            role={toast.variant === "error" ? "alert" : "status"}
            aria-live={toast.variant === "error" ? "assertive" : "polite"}
            className={cn(
              "pointer-events-auto flex items-start gap-2 overflow-hidden rounded-lg border px-3 py-2.5 shadow-2xl backdrop-blur",
              variantClasses[toast.variant],
            )}
          >
            <span className={cn("mt-1 h-2 w-2 shrink-0 rounded-full", variantAccent[toast.variant])} />
            <div className="min-w-0 flex-1">
              <p className="text-sm font-medium">{toast.title}</p>
              {toast.description ? <p className="mt-0.5 text-xs opacity-80">{toast.description}</p> : null}
            </div>
            <button
              type="button"
              onClick={() => dismiss(toast.id)}
              aria-label="Dismiss notification"
              className="rounded p-0.5 opacity-60 transition-opacity hover:opacity-100"
            >
              <svg viewBox="0 0 20 20" fill="none" stroke="currentColor" strokeWidth="1.5" className="h-3.5 w-3.5">
                <path d="M5 5l10 10M15 5L5 15" strokeLinecap="round" />
              </svg>
            </button>
          </div>
        ))}
      </div>
    </ToastContext.Provider>
  );
}

export function useToast(): (toast: ToastInput) => void {
  const context = useContext(ToastContext);
  if (!context) throw new Error("useToast must be used inside a ToastProvider");
  return context.pushToast;
}
