import { act, renderHook } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { REDO_WINDOW_MS, useRedoWindow } from "../useRedoWindow";

beforeEach(() => {
  vi.useFakeTimers();
});

afterEach(() => {
  vi.useRealTimers();
});

describe("useRedoWindow", () => {
  it("expires the offer", () => {
    const onRedo = vi.fn();
    const { result } = renderHook(() => useRedoWindow(onRedo));
    act(() => result.current.offerRedo(["a"]));
    expect(result.current.offer).not.toBeNull();

    act(() => {
      vi.advanceTimersByTime(REDO_WINDOW_MS + 1);
    });
    expect(result.current.offer).toBeNull();
    act(() => result.current.redo());
    expect(onRedo).not.toHaveBeenCalled();
  });

  it("cannot redo the same offer twice", () => {
    const onRedo = vi.fn();
    const { result } = renderHook(() => useRedoWindow(onRedo));
    act(() => result.current.offerRedo(["a"]));
    act(() => {
      result.current.redo();
      result.current.redo();
    });
    expect(onRedo).toHaveBeenCalledTimes(1);
  });

  it("refuses an offer past its deadline even before the timer runs", () => {
    const onRedo = vi.fn();
    const { result } = renderHook(() => useRedoWindow(onRedo));
    act(() => result.current.offerRedo(["a"]));
    act(() => vi.setSystemTime(Date.now() + REDO_WINDOW_MS + 1));
    act(() => result.current.redo());
    expect(onRedo).not.toHaveBeenCalled();
  });
});
