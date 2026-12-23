import { cn } from "./cn";

/**
 * Loading indicator. Defaults to an announced status; pass label="" when
 * visible text next to it already says what is loading, so screen readers do
 * not hear "Loading" twice.
 */
export function Spinner({ className, label = "Loading" }: { className?: string; label?: string }) {
  const decorative = label === "";
  return (
    <svg
      className={cn("h-5 w-5 animate-spin text-indigo-600 dark:text-indigo-300", className)}
      viewBox="0 0 24 24"
      fill="none"
      role={decorative ? undefined : "status"}
      aria-label={decorative ? undefined : label}
      aria-hidden={decorative || undefined}
    >
      <circle className="opacity-20" cx="12" cy="12" r="10" stroke="currentColor" strokeWidth="4" />
      <path className="opacity-90" fill="currentColor" d="M4 12a8 8 0 0 1 8-8v4a4 4 0 0 0-4 4H4z" />
    </svg>
  );
}
