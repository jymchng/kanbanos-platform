import { useOnlineStatus } from "@/lib/offline";

/**
 * Page-level offline banner. TanStack Query pauses reads and non-idempotent
 * writes while offline and resumes them on reconnect; the banner tells the
 * user why nothing is updating instead of leaving a stale board on screen.
 */
export function OfflineBanner() {
  const online = useOnlineStatus();
  if (online) return null;
  return (
    <div
      role="status"
      aria-live="polite"
      className="flex shrink-0 items-center gap-2 border-b border-amber-800/60 bg-amber-950/50 px-3 py-1.5 text-[11px] text-amber-200 md:px-4"
    >
      <span aria-hidden="true" className="h-1.5 w-1.5 shrink-0 rounded-full bg-amber-400" />
      <span>
        You are offline. Showing the last loaded data; changes are queued and sent when the
        connection returns.
      </span>
    </div>
  );
}
