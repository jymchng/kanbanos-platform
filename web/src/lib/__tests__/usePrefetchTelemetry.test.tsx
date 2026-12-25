import { QueryClient } from "@tanstack/react-query";
import { act, renderHook } from "@testing-library/react";
import { beforeEach, describe, expect, it, vi } from "vitest";
import { getPrefetchBudget } from "../prefetchBudget";
import { writePrefetchSettings } from "../prefetchSettings";
import { usePrefetchTelemetry } from "../usePrefetchTelemetry";

beforeEach(() => {
  window.localStorage.clear();
  writePrefetchSettings({ enabled: true, idleWarmup: false, budget: 1 });
});

describe("usePrefetchTelemetry", () => {
  it("reflects misses, hits and evictions without a re-render loop", async () => {
    const client = new QueryClient();
    const budget = getPrefetchBudget(client);
    const { result } = renderHook(() => usePrefetchTelemetry(client));
    expect(result.current).toMatchObject({ hits: 0, misses: 0, evictions: 0 });

    await act(async () => {
      await budget.prefetch({ queryKey: ["a"], queryFn: async () => 1 });
    });
    expect(result.current.misses).toBe(1);
    expect(result.current.activeKeys).toEqual([JSON.stringify(["a"])]);

    await act(async () => {
      await budget.prefetch({ queryKey: ["a"], queryFn: async () => 1 });
    });
    expect(result.current.hits).toBe(1);

    await act(async () => {
      await budget.prefetch({ queryKey: ["b"], queryFn: async () => 2 });
    });
    expect(result.current.evictions).toBe(1);
    expect(result.current.activeKeys).toEqual([JSON.stringify(["b"])]);
  });

  it("keeps the snapshot and stays silent when a lookup changes nothing", async () => {
    const client = new QueryClient();
    const budget = getPrefetchBudget(client);
    await budget.prefetch({ queryKey: ["a"], queryFn: async () => 1 });
    const listener = vi.fn();
    budget.subscribe(listener);
    const snapshot = budget.getTelemetry();

    getPrefetchBudget(client);

    expect(listener).not.toHaveBeenCalled();
    expect(budget.getTelemetry()).toBe(snapshot);
  });

  it("unsubscribes on unmount", async () => {
    const client = new QueryClient();
    const budget = getPrefetchBudget(client);
    const unsubscribe = vi.fn();
    const subscribe = vi.spyOn(budget, "subscribe").mockReturnValue(unsubscribe);
    const { unmount } = renderHook(() => usePrefetchTelemetry(client));
    expect(subscribe).toHaveBeenCalledTimes(1);

    unmount();
    expect(unsubscribe).toHaveBeenCalledTimes(1);
  });
});
