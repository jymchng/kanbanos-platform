import { act, renderHook } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { PREFETCH_INTENT_DELAY_MS, usePrefetchOnIntent } from "../usePrefetchOnIntent";

beforeEach(() => {
  vi.useFakeTimers();
});

afterEach(() => {
  vi.useRealTimers();
  vi.restoreAllMocks();
});

function setOnline(online: boolean) {
  Object.defineProperty(navigator, "onLine", { configurable: true, value: online });
}

describe("usePrefetchOnIntent", () => {
  it("prefetches once after hovering for the dwell time", () => {
    const prefetch = vi.fn();
    const { result } = renderHook(() => usePrefetchOnIntent(prefetch));

    act(() => result.current.onMouseEnter());
    expect(prefetch).not.toHaveBeenCalled();

    act(() => vi.advanceTimersByTime(PREFETCH_INTENT_DELAY_MS));
    expect(prefetch).toHaveBeenCalledTimes(1);
  });

  it("cancels the prefetch when the pointer leaves before the delay", () => {
    const prefetch = vi.fn();
    const { result } = renderHook(() => usePrefetchOnIntent(prefetch));

    act(() => result.current.onMouseEnter());
    act(() => vi.advanceTimersByTime(PREFETCH_INTENT_DELAY_MS - 20));
    act(() => result.current.onMouseLeave());
    act(() => vi.advanceTimersByTime(500));

    expect(prefetch).not.toHaveBeenCalled();
  });

  it("treats focus as intent and blur as cancellation", () => {
    const prefetch = vi.fn();
    const { result } = renderHook(() => usePrefetchOnIntent(prefetch));

    act(() => result.current.onFocus());
    act(() => vi.advanceTimersByTime(PREFETCH_INTENT_DELAY_MS));
    expect(prefetch).toHaveBeenCalledTimes(1);

    act(() => result.current.onFocus());
    act(() => result.current.onBlur());
    act(() => vi.advanceTimersByTime(PREFETCH_INTENT_DELAY_MS));
    expect(prefetch).toHaveBeenCalledTimes(1);
  });

  it("keeps one timer when enter fires repeatedly", () => {
    const prefetch = vi.fn();
    const { result } = renderHook(() => usePrefetchOnIntent(prefetch));

    act(() => result.current.onMouseEnter());
    act(() => vi.advanceTimersByTime(60));
    act(() => result.current.onMouseEnter());
    act(() => vi.advanceTimersByTime(60));
    expect(prefetch).not.toHaveBeenCalled();

    act(() => vi.advanceTimersByTime(60));
    expect(prefetch).toHaveBeenCalledTimes(1);
  });

  it("does not prefetch while offline", () => {
    setOnline(false);
    const prefetch = vi.fn();
    const { result } = renderHook(() => usePrefetchOnIntent(prefetch));

    act(() => result.current.onMouseEnter());
    act(() => vi.advanceTimersByTime(PREFETCH_INTENT_DELAY_MS * 4));

    expect(prefetch).not.toHaveBeenCalled();
    setOnline(true);
  });

  it("does not prefetch when disabled", () => {
    const prefetch = vi.fn();
    const { result } = renderHook(() => usePrefetchOnIntent(prefetch, { enabled: false }));

    act(() => result.current.onMouseEnter());
    act(() => vi.advanceTimersByTime(PREFETCH_INTENT_DELAY_MS * 4));

    expect(prefetch).not.toHaveBeenCalled();
  });

  it("cancels a pending prefetch on unmount", () => {
    const prefetch = vi.fn();
    const { result, unmount } = renderHook(() => usePrefetchOnIntent(prefetch));

    act(() => result.current.onMouseEnter());
    unmount();
    act(() => vi.advanceTimersByTime(PREFETCH_INTENT_DELAY_MS * 4));

    expect(prefetch).not.toHaveBeenCalled();
  });

  it("keeps handler identity across an unrelated rerender", () => {
    const { result, rerender } = renderHook(() => usePrefetchOnIntent(vi.fn()));
    const first = result.current;
    rerender();
    expect(result.current).toBe(first);
  });

  it("changes handler identity when the delay changes", () => {
    const { result, rerender } = renderHook(
      ({ delay }) => usePrefetchOnIntent(vi.fn(), { delay }),
      { initialProps: { delay: 120 } },
    );
    const first = result.current;
    rerender({ delay: 200 });
    expect(result.current).not.toBe(first);
  });
});
