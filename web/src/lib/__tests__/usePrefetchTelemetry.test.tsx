import { QueryClient } from "@tanstack/react-query";
import { act, renderHook } from "@testing-library/react";
import { beforeEach, describe, expect, it } from "vitest";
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
});
