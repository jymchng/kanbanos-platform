import { onlineManager, useMutation } from "@tanstack/react-query";
import type { UseMutationOptions, UseMutationResult } from "@tanstack/react-query";
import { useCallback, useEffect, useRef, useSyncExternalStore } from "react";

/**
 * Subscribes to TanStack Query's online manager, which already listens to the
 * browser's online/offline events. Using it as the single source of truth keeps
 * the banner, the mutation pause/resume queue and tests in sync.
 */
export function useOnlineStatus(): boolean {
  return useSyncExternalStore(
    (listener) => onlineManager.subscribe(listener),
    () => onlineManager.isOnline(),
    () => true,
  );
}

export type OfflineMutationResult<TData, TError, TVariables, TContext> =
  UseMutationResult<TData, TError, TVariables, TContext> & { isOffline: boolean };

/**
 * useMutation for non-idempotent writes. While offline, React Query pauses the
 * mutation (networkMode "online") and replays it on reconnect; this wrapper
 * additionally queues at most one action per hook instance so repeated clicks
 * cannot enqueue duplicates. The queued flag is cleared as soon as the
 * connection returns, before the paused mutation resumes.
 */
export function useOfflineMutation<TData = unknown, TError = Error, TVariables = void, TContext = unknown>(
  options: UseMutationOptions<TData, TError, TVariables, TContext>,
): OfflineMutationResult<TData, TError, TVariables, TContext> {
  const online = useOnlineStatus();
  const mutation = useMutation(options);
  const queued = useRef(false);

  useEffect(() => {
    if (online) queued.current = false;
  }, [online]);

  const mutate: typeof mutation.mutate = useCallback(
    (...args: Parameters<typeof mutation.mutate>) => {
      if (!online) {
        if (queued.current || mutation.isPending) return;
        queued.current = true;
      }
      mutation.mutate(...args);
    },
    [online, mutation.mutate, mutation.isPending],
  );

  return { ...mutation, mutate, isOffline: !online };
}
