import { SyntheticEvent, useCallback, useEffect, useMemo, useRef } from "react";
import { usePrefetchOnIntent, PrefetchIntentOptions } from "./usePrefetchOnIntent";

export interface ListPrefetchHandlers {
  onMouseOver: (event: SyntheticEvent) => void;
  onMouseOut: (event: SyntheticEvent) => void;
  onFocus: (event: SyntheticEvent) => void;
  onBlur: (event: SyntheticEvent) => void;
}

/**
 * Row-level intent prefetching for long lists. Rows opt in with a
 * `data-prefetch-id` attribute; hovering or focusing a row schedules one
 * prefetch for that id, and leaving the row (or moving to another row) cancels
 * the pending one. One hook per list keeps the timer count bounded no matter
 * how many rows are rendered.
 */
export function useListPrefetch(
  prefetch: (id: string) => void,
  options: PrefetchIntentOptions = {},
): ListPrefetchHandlers {
  const currentId = useRef<string | null>(null);
  const prefetchRef = useRef(prefetch);

  useEffect(() => {
    prefetchRef.current = prefetch;
  }, [prefetch]);

  const intent = usePrefetchOnIntent(
    () => {
      if (currentId.current !== null) prefetchRef.current(currentId.current);
    },
    options,
  );

  const enter = useCallback(
    (event: SyntheticEvent) => {
      const row = (event.target as HTMLElement).closest?.("[data-prefetch-id]");
      const id = row?.getAttribute("data-prefetch-id");
      if (!id || id === currentId.current) return;
      currentId.current = id;
      intent.onMouseEnter();
    },
    [intent],
  );

  const leave = useCallback(
    (event: SyntheticEvent) => {
      const row = (event.target as HTMLElement).closest?.("[data-prefetch-id]");
      if (!row) return;
      const related = (event as unknown as { relatedTarget?: Node | null }).relatedTarget ?? null;
      if (related && row.contains(related)) return;
      if (currentId.current !== row.getAttribute("data-prefetch-id")) return;
      currentId.current = null;
      intent.onMouseLeave();
    },
    [intent],
  );

  return useMemo(
    () => ({ onMouseOver: enter, onMouseOut: leave, onFocus: enter, onBlur: leave }),
    [enter, leave],
  );
}
