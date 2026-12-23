import { useCallback, useEffect, useMemo, useRef } from "react";

/** Default dwell time before a hover/focus is treated as intent. */
export const PREFETCH_INTENT_DELAY_MS = 120;

export interface PrefetchIntentHandlers {
  onMouseEnter: () => void;
  onMouseLeave: () => void;
  onFocus: () => void;
  onBlur: () => void;
}

export interface PrefetchIntentOptions {
  /** Dwell time in milliseconds before prefetching. */
  delay?: number;
  /** Set false to disable prefetching (for example while offline). */
  enabled?: boolean;
}

function isOnline(): boolean {
  return typeof navigator === "undefined" || navigator.onLine !== false;
}

/**
 * Turns hover/focus into a delayed prefetch signal. Leaving or blurring before
 * the delay elapses cancels the work, so quick pointer passes cost nothing.
 * Repeated enters only keep one timer, so a prefetch is scheduled at most once.
 */
export function usePrefetchOnIntent(
  prefetch: () => void,
  options: PrefetchIntentOptions = {},
): PrefetchIntentHandlers {
  const { delay = PREFETCH_INTENT_DELAY_MS, enabled = true } = options;
  const timer = useRef<ReturnType<typeof setTimeout> | null>(null);
  const prefetchRef = useRef(prefetch);

  useEffect(() => {
    prefetchRef.current = prefetch;
  }, [prefetch]);

  const cancel = useCallback(() => {
    if (timer.current !== null) {
      clearTimeout(timer.current);
      timer.current = null;
    }
  }, []);

  const schedule = useCallback(() => {
    if (!enabled || !isOnline()) return;
    cancel();
    timer.current = setTimeout(() => {
      timer.current = null;
      prefetchRef.current();
    }, delay);
  }, [cancel, delay, enabled]);

  useEffect(() => cancel, [cancel]);

  return useMemo(
    () => ({ onMouseEnter: schedule, onMouseLeave: cancel, onFocus: schedule, onBlur: cancel }),
    [cancel, schedule],
  );
}
