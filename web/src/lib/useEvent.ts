import { useCallback, useLayoutEffect, useRef } from "react";

/**
 * Returns a callback with a stable identity that always invokes the latest
 * version of `handler`. Useful for event props passed to memoized children:
 * the child can bail out of re-rendering while the handler still sees the
 * current state and props of the parent.
 */
export function useEvent<T extends (...args: never[]) => unknown>(handler: T): T {
  const handlerRef = useRef(handler);

  useLayoutEffect(() => {
    handlerRef.current = handler;
  });

  return useCallback(((...args: Parameters<T>) => handlerRef.current(...args)) as T, []);
}
