import { QueryClient } from "@tanstack/react-query";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { scheduleIdleWarmup, type IdleDeadlineLike, type IdleScheduler } from "../idlePrefetch";
import { writePrefetchSettings } from "../prefetchSettings";

function makeScheduler() {
  const queue: Array<{ callback: (deadline: IdleDeadlineLike) => void; handle: number }> = [];
  let nextHandle = 1;
  const scheduler: IdleScheduler & {
    flush: (deadline?: Partial<IdleDeadlineLike>) => void;
    pending: () => number;
  } = {
    request: vi.fn((callback) => {
      const handle = nextHandle++;
      queue.push({ callback, handle });
      return handle;
    }),
    cancel: vi.fn((handle) => {
      const index = queue.findIndex((entry) => entry.handle === handle);
      if (index >= 0) queue.splice(index, 1);
    }),
    flush: (deadline = {}) => {
      const entry = queue.shift();
      entry?.callback({ didTimeout: false, timeRemaining: () => 50, ...deadline });
    },
    pending: () => queue.length,
  };
  return scheduler;
}

const job = (n: number) => ({ queryKey: ["idle", n], queryFn: async () => n });

beforeEach(() => {
  window.localStorage.clear();
  writePrefetchSettings({ enabled: true, idleWarmup: true, budget: 20 });
});

afterEach(() => {
  Object.defineProperty(navigator, "onLine", { configurable: true, value: true });
  delete (navigator as Navigator & { connection?: unknown }).connection;
});

describe("scheduleIdleWarmup", () => {
  it("warms one query per idle slice", async () => {
    const client = new QueryClient();
    const scheduler = makeScheduler();
    const cancel = scheduleIdleWarmup(client, [job(1), job(2)], { scheduler });

    expect(scheduler.request).toHaveBeenCalledTimes(1);
    scheduler.flush();
    await vi.waitFor(() => expect(client.getQueryData(["idle", 1])).toBe(1));
    expect(scheduler.pending()).toBe(1);

    scheduler.flush();
    await vi.waitFor(() => expect(client.getQueryData(["idle", 2])).toBe(2));
    expect(scheduler.pending()).toBe(0);
    cancel();
  });

  it("stops scheduling when no idle time remains", () => {
    const client = new QueryClient();
    const scheduler = makeScheduler();
    scheduleIdleWarmup(client, [job(1), job(2)], { scheduler });

    scheduler.flush({ timeRemaining: () => 0, didTimeout: false });

    expect(scheduler.pending()).toBe(0);
  });

  it("cancels the pending idle callback", () => {
    const client = new QueryClient();
    const scheduler = makeScheduler();
    const cancel = scheduleIdleWarmup(client, [job(1)], { scheduler });

    cancel();
    scheduler.flush();

    expect(scheduler.cancel).toHaveBeenCalledTimes(1);
    expect(client.getQueryData(["idle", 1])).toBeUndefined();
  });

  it("does nothing when idle warmup is disabled", () => {
    writePrefetchSettings({ idleWarmup: false });
    const scheduler = makeScheduler();
    scheduleIdleWarmup(new QueryClient(), [job(1)], { scheduler });
    expect(scheduler.request).not.toHaveBeenCalled();
  });

  it("does nothing while offline", () => {
    Object.defineProperty(navigator, "onLine", { configurable: true, value: false });
    const scheduler = makeScheduler();
    scheduleIdleWarmup(new QueryClient(), [job(1)], { scheduler });
    expect(scheduler.request).not.toHaveBeenCalled();
  });

  it("does nothing when data saver is on", () => {
    Object.defineProperty(navigator, "connection", { configurable: true, value: { saveData: true } });
    const scheduler = makeScheduler();
    scheduleIdleWarmup(new QueryClient(), [job(1)], { scheduler });
    expect(scheduler.request).not.toHaveBeenCalled();
  });

  it("stays inside the cache budget", async () => {
    writePrefetchSettings({ budget: 1 });
    const client = new QueryClient();
    const scheduler = makeScheduler();
    scheduleIdleWarmup(client, [job(1), job(2), job(3)], { scheduler });

    scheduler.flush();
    scheduler.flush();
    scheduler.flush();

    await vi.waitFor(() => expect(client.getQueryData(["idle", 3])).toBe(3));
    expect(client.getQueryData(["idle", 1])).toBeUndefined();
    expect(client.getQueryData(["idle", 2])).toBeUndefined();
  });

  it("skips queries that are already cached", () => {
    const client = new QueryClient();
    client.setQueryData(["idle", 1], 99);
    const scheduler = makeScheduler();
    const queryFn = vi.fn(async () => 1);
    scheduleIdleWarmup(client, [{ queryKey: ["idle", 1], queryFn }], { scheduler });

    scheduler.flush();

    expect(queryFn).not.toHaveBeenCalled();
    expect(client.getQueryData(["idle", 1])).toBe(99);
  });
});
