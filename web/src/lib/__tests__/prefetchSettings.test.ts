import { act, renderHook } from "@testing-library/react";
import { beforeEach, describe, expect, it, vi } from "vitest";
import {
  clampPrefetchBudget,
  DEFAULT_PREFETCH_SETTINGS,
  readPrefetchSettings,
  subscribePrefetchSettings,
  usePrefetchSettings,
  writePrefetchSettings,
} from "../prefetchSettings";

beforeEach(() => window.localStorage.clear());

describe("prefetchSettings", () => {
  it("defaults to enabled with a 20-key budget", () => {
    expect(readPrefetchSettings()).toEqual(DEFAULT_PREFETCH_SETTINGS);
  });

  it("clamps the budget into the supported range", () => {
    expect(clampPrefetchBudget(0)).toBe(1);
    expect(clampPrefetchBudget(7.6)).toBe(8);
    expect(clampPrefetchBudget(500)).toBe(100);
    expect(clampPrefetchBudget(Number.NaN)).toBe(20);
  });

  it("keeps idle warmup opt-in", () => {
    expect(readPrefetchSettings().idleWarmup).toBe(false);
    writePrefetchSettings({ idleWarmup: true });
    expect(readPrefetchSettings().idleWarmup).toBe(true);
  });

  it("parses the stored value once and re-parses only when it changes", () => {
    writePrefetchSettings({ budget: 3 });
    const parse = vi.spyOn(JSON, "parse");
    try {
      expect(readPrefetchSettings().budget).toBe(3);
      expect(readPrefetchSettings().budget).toBe(3);
      expect(parse).not.toHaveBeenCalled();

      window.localStorage.setItem(
        "kanbanos.prefetch.settings",
        JSON.stringify({ budget: 4, enabled: true, idleWarmup: false }),
      );
      expect(readPrefetchSettings().budget).toBe(4);
      expect(parse).toHaveBeenCalledTimes(1);
    } finally {
      parse.mockRestore();
    }
  });

  it("persists changes and falls back to defaults for corrupt data", () => {
    writePrefetchSettings({ enabled: false, budget: 5 });
    expect(readPrefetchSettings()).toEqual({ enabled: false, budget: 5, idleWarmup: false });

    window.localStorage.setItem("kanbanos.prefetch.settings", "{not json");
    expect(readPrefetchSettings()).toEqual(DEFAULT_PREFETCH_SETTINGS);
  });

  it("notifies subscribers when settings change", () => {
    const listener = vi.fn();
    const unsubscribe = subscribePrefetchSettings(listener);
    writePrefetchSettings({ budget: 9 });
    expect(listener).toHaveBeenCalledTimes(1);
    unsubscribe();
    writePrefetchSettings({ budget: 10 });
    expect(listener).toHaveBeenCalledTimes(1);
  });

  it("keeps the same object for an unchanged value", () => {
    const { result, rerender } = renderHook(() => usePrefetchSettings());
    const first = result.current;
    rerender();
    expect(result.current).toBe(first);

    act(() => writePrefetchSettings({ budget: 4 }));
    expect(result.current).not.toBe(first);
    expect(result.current.budget).toBe(4);
  });

  it("re-renders the hook when settings change", () => {
    const { result } = renderHook(() => usePrefetchSettings());
    expect(result.current).toEqual(DEFAULT_PREFETCH_SETTINGS);

    act(() => writePrefetchSettings({ enabled: false, budget: 3 }));
    expect(result.current).toEqual({ enabled: false, budget: 3, idleWarmup: false });
  });
});
