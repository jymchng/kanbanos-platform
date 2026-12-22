import { useCallback, useEffect, useState } from "react";
import { getSessionIdentity } from "@/lib/api";

const TOUR_DONE_PREFIX = "kanbanos_tour_done";
export const TOUR_EVENT = "kanbanos:start-tour";

/** Completion is per identity so a shared browser does not hide the tour from the next person. */
export function tourDoneKey(identityId: string): string {
  return `${TOUR_DONE_PREFIX}:${identityId || "anonymous"}`;
}

export function tourDone(identityId: string): boolean {
  try {
    return window.localStorage.getItem(tourDoneKey(identityId)) === "1";
  } catch {
    return false;
  }
}

export function markTourDone(identityId: string): void {
  try {
    window.localStorage.setItem(tourDoneKey(identityId), "1");
  } catch {
    // Storage unavailable: the tour simply may reopen next time.
  }
}

/** Asks the shell to open the tour (used by Settings' replay button). */
export function requestTour(): void {
  if (typeof window === "undefined") return;
  window.dispatchEvent(new Event(TOUR_EVENT));
}

/**
 * First-run tour state: opens once per browser until skipped/finished, and
 * reopens on a replay request even after it was dismissed.
 */
export function useTour() {
  const identityId = getSessionIdentity()?.id ?? "";
  const [open, setOpen] = useState(() => !tourDone(identityId));

  useEffect(() => {
    const start = () => setOpen(true);
    window.addEventListener(TOUR_EVENT, start);
    return () => window.removeEventListener(TOUR_EVENT, start);
  }, []);

  const close = useCallback(() => {
    markTourDone(identityId);
    setOpen(false);
  }, [identityId]);

  return { open, close };
}
