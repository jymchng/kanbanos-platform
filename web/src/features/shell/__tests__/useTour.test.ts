import { act, renderHook } from "@testing-library/react";
import { beforeEach, describe, expect, it } from "vitest";
import { TOUR_DONE_KEY, requestTour, useTour } from "../useTour";

beforeEach(() => {
  window.localStorage.clear();
});

describe("useTour", () => {
  it("opens on first run and closes as done", () => {
    const { result } = renderHook(() => useTour());
    expect(result.current.open).toBe(true);

    act(() => result.current.close());
    expect(result.current.open).toBe(false);
    expect(window.localStorage.getItem(TOUR_DONE_KEY)).toBe("1");
  });

  it("does not auto-open again once done", () => {
    window.localStorage.setItem(TOUR_DONE_KEY, "1");
    const { result } = renderHook(() => useTour());
    expect(result.current.open).toBe(false);
  });

  it("replays on request even after it was dismissed", () => {
    window.localStorage.setItem(TOUR_DONE_KEY, "1");
    const { result } = renderHook(() => useTour());
    expect(result.current.open).toBe(false);

    act(() => requestTour());
    expect(result.current.open).toBe(true);
    expect(window.localStorage.getItem(TOUR_DONE_KEY)).toBe("1");
  });
});
