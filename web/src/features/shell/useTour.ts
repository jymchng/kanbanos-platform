import { useCallback, useEffect, useState } from "react";

export const TOUR_DONE_KEY = "kanbanos_tour_done";
export const TOUR_EVENT = "kanbanos:start-tour";

export function tourDone(): boolean {
  try {
    return window.localStorage.getItem(TOUR_DONE_KEY) === "1";
  } catch {
    return false;
  }
}

export function markTourDone(): void {
  try {
    window.localStorage.setItem(TOUR_DONE_KEY, "1");
  } catch {
    // Storage unavailable: the tour simply may reopen next time.
  }
}

export function resetTour(): void {
  try {
    window.localStorage.removeItem(TOUR_DONE_KEY);
  } catch {
    // Nothing to reset.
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
  const [open, setOpen] = useState(() => !tourDone());

  useEffect(() => {
    const start = () => setOpen(true);
    window.addEventListener(TOUR_EVENT, start);
    return () => window.removeEventListener(TOUR_EVENT, start);
  }, []);

  const close = useCallback(() => {
    markTourDone();
    setOpen(false);
  }, []);

  const replay = useCallback(() => {
    resetTour();
    setOpen(true);
  }, []);

  return { open, close, replay };
}
