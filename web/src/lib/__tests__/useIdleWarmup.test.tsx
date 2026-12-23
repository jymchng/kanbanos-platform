import { QueryClient } from "@tanstack/react-query";
import { act, renderHook } from "@testing-library/react";
import { beforeEach, describe, expect, it, vi } from "vitest";
import { useIdleWarmup, type IdleDeadlineLike, type IdleScheduler } from "../idlePrefetch";
import { writePrefetchSettings } from "../prefetchSettings";

function makeScheduler() {
  const queue: Array<{ callback: (deadline: IdleDeadlineLike) => void; handle: number }> = [];
  let nextHandle = 1;
  const scheduler: IdleScheduler & { flush: () => void; pending: () => number } = {
    request: vi.fn((callback) => {
      const handle = nextHandle++;
      queue.push({ callback, handle });
      return handle;
    }),
    cancel: vi.fn((handle) => {
      const index = queue.findIndex((entry) => entry.handle === handle);
      if (index >= 0) queue.splice(index, 1);
    }),
    flush: () => {
      queue.shift()?.callback({ didTimeout: false, timeRemaining: () => 50 });
    },
    pending: () => queue.length,
  };
  return scheduler;
}

const job = (n: number) => ({ queryKey: ["hook", n], queryFn: async () => n });

beforeEach(() => {
  window.localStorage.clear();
  writePrefetchSettings({ enabled: true, idleWarmup: true, budget: 20 });
  Object.defineProperty(navigator, "onLine", { configurable: true, value: true });
});

describe("useIdleWarmup", () => {
  it("schedules on mount and warms the query", async () => {
    const client = new QueryClient();
    const scheduler = makeScheduler();
    renderHook(() => useIdleWarmup(client, [job(1)], { scheduler }));

    expect(scheduler.request).toHaveBeenCalledTimes(1);
    act(() => scheduler.flush());

    await vi.waitFor(() => expect(client.getQueryData(["hook", 1])).toBe(1));
  });

  it("cancels the pending idle callback on unmount", () => {
    const client = new QueryClient();
    const scheduler = makeScheduler();
    const { unmount } = renderHook(() => useIdleWarmup(client, [job(1)], { scheduler }));

    unmount();

    expect(scheduler.cancel).toHaveBeenCalledTimes(1);
    scheduler.flush();
    expect(client.getQueryData(["hook", 1])).toBeUndefined();
  });

  it("does nothing when idle warmup is disabled", () => {
    writePrefetchSettings({ idleWarmup: false });
    const scheduler = makeScheduler();
    renderHook(() => useIdleWarmup(new QueryClient(), [job(1)], { scheduler }));

    expect(scheduler.request).not.toHaveBeenCalled();
  });

  it("stops when the setting is turned off", () => {
    const scheduler = makeScheduler();
    renderHook(() => useIdleWarmup(new QueryClient(), [job(1)], { scheduler }));
    expect(scheduler.request).toHaveBeenCalledTimes(1);

    act(() => writePrefetchSettings({ idleWarmup: false }));

    expect(scheduler.cancel).toHaveBeenCalled();
    expect(scheduler.pending()).toBe(0);
  });
});
