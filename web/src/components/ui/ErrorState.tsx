import React from "react";

export interface ErrorStateProps {
  title?: string;
  description?: string;
  onRetry?: () => void;
  retryLabel?: string;
  action?: React.ReactNode;
  className?: string;
}

/** Inline error panel with an optional retry affordance. */
export function ErrorState({
  title = "Something went wrong",
  description,
  onRetry,
  retryLabel = "Try again",
  action,
  className,
}: ErrorStateProps) {
  return (
    <div
      role="alert"
      className={
        "flex flex-col items-center justify-center rounded-lg border border-red-900/60 bg-red-950/30 px-6 py-8 text-center " +
        (className ?? "")
      }
    >
      <span className="flex h-8 w-8 items-center justify-center rounded-full bg-red-500/15 text-red-300">
        <svg viewBox="0 0 20 20" fill="none" stroke="currentColor" strokeWidth="1.5" className="h-4 w-4">
          <path d="M10 6v5M10 14h.01" strokeLinecap="round" />
          <circle cx="10" cy="10" r="7.5" />
        </svg>
      </span>
      <h2 className="mt-2 text-sm font-medium text-red-200">{title}</h2>
      {description ? <p className="mt-1 max-w-sm text-xs text-red-300/80">{description}</p> : null}
      {onRetry ? (
        <button
          type="button"
          onClick={onRetry}
          className="mt-3 rounded-md border border-red-800 bg-red-950/60 px-3 py-1.5 text-xs font-medium text-red-200 hover:bg-red-900/60"
        >
          {retryLabel}
        </button>
      ) : null}
      {action ? <div className="mt-3">{action}</div> : null}
    </div>
  );
}
