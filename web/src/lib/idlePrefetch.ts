import type { QueryClient, QueryFunction, QueryKey } from "@tanstack/react-query";
import { useEffect, useRef } from "react";
import { getPrefetchBudget } from "./prefetchBudget";
import { readPrefetchSettings, usePrefetchSettings } from "./prefetchSettings";

export interface IdleDeadlineLike {
  didTimeout: boolean;
  timeRemaining: () => number;
}

/** Injectable so tests can drive idle slices deterministically. */
export interface IdleScheduler {
  request(callback: (deadline: IdleDeadlineLike) => void, options?: { timeout?: number }): number;
  cancel(handle: number): void;
}

export const browserIdleScheduler: IdleScheduler = {
  request(callback, options) {
    if (typeof window !== "undefined" && typeof window.requestIdleCallback === "function") {
      return window.requestIdleCallback(callback, options);
    }
    // Safari before 15.4 and jsdom: a timeout is the safe fallback.
    return window.setTimeout(() => callback({ didTimeout: true, timeRemaining: () => 0 }), 1);
  },
  cancel(handle) {
    if (typeof window !== "undefined" && typeof window.cancelIdleCallback === "function") {
      window.cancelIdleCallback(handle);
    } else {
      window.clearTimeout(handle);
    }
  },
};

export interface IdleWarmupJob {
  queryKey: QueryKey;
  queryFn: QueryFunction<unknown>;
}

function saveDataEnabled(): boolean {
  const connection = (navigator as Navigator & { connection?: { saveData?: boolean } }).connection;
  return connection?.saveData === true;
}

/** Offline, data-saver and user settings all gate the warmup. */
export function idleWarmupAllowed(): boolean {
  const settings = readPrefetchSettings();
  if (!settings.enabled || !settings.idleWarmup) return false;
  if (typeof navigator !== "undefined" && navigator.onLine === false) return false;
  return !saveDataEnabled();
}

export interface IdleWarmupOptions {
  scheduler?: IdleScheduler;
  /** requestIdleCallback timeout, so warmup still runs on a busy page. */
  timeout?: number;
  /** Minimum remaining idle time before scheduling another job. */
  minTimeRemaining?: number;
}

/**
 * Warms likely next queries during idle time. At most one query is started per
 * idle slice and another slice is only requested while the browser reports
 * spare time, so typing and scrolling are never blocked. Every request goes
 * through the shared prefetch budget. Returns a cancel function.
 */
export function scheduleIdleWarmup(
  client: QueryClient,
  jobs: IdleWarmupJob[],
  options: IdleWarmupOptions = {},
): () => void {
  const scheduler = options.scheduler ?? browserIdleScheduler;
  const timeout = options.timeout ?? 2000;
  const minTimeRemaining = options.minTimeRemaining ?? 2;
  const queue = [...jobs];
  let cancelled = false;
  let handle: number | null = null;

  const scheduleNext = () => {
    if (cancelled || queue.length === 0) return;
    handle = scheduler.request(run, { timeout });
  };

  const run = (deadline: IdleDeadlineLike) => {
    handle = null;
    if (cancelled) return;
    // Re-check each slice: the user may have gone offline or disabled it.
    if (!idleWarmupAllowed()) return;

    const job = queue.shift();
    if (job && client.getQueryData(job.queryKey) === undefined) {
      void getPrefetchBudget(client).prefetch(job);
    }
    if (deadline.didTimeout || deadline.timeRemaining() > minTimeRemaining) scheduleNext();
  };

  if (idleWarmupAllowed()) scheduleNext();

  return () => {
    cancelled = true;
    if (handle !== null) scheduler.cancel(handle);
    handle = null;
  };
}

/**
 * Opt-in idle warmup for a component. Re-schedules when the prefetch settings
 * change and cancels on unmount.
 */
export function useIdleWarmup(
  client: QueryClient,
  jobs: IdleWarmupJob[],
  options: { enabled?: boolean } & IdleWarmupOptions = {},
): void {
  const { enabled = true, ...scheduleOptions } = options;
  const settings = usePrefetchSettings();
  const jobsRef = useRef(jobs);

  useEffect(() => {
    jobsRef.current = jobs;
  }, [jobs]);

  useEffect(() => {
    if (!enabled) return;
    return scheduleIdleWarmup(client, jobsRef.current, scheduleOptions);
    // Settings are dependencies: toggling the opt-in starts or stops warmup.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [client, enabled, settings.enabled, settings.idleWarmup, settings.budget]);
}
