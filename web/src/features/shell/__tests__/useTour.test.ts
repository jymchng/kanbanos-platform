import { act, renderHook } from "@testing-library/react";
import { beforeEach, describe, expect, it } from "vitest";
import { markTourDone, requestTour, tourDone, tourDoneKey, useTour } from "../useTour";

beforeEach(() => {
  window.localStorage.clear();
});

describe("useTour", () => {
  it("opens on first run and closes as done", () => {
    const { result } = renderHook(() => useTour());
    expect(result.current.open).toBe(true);

    act(() => result.current.close());
    expect(result.current.open).toBe(false);
    expect(window.localStorage.getItem(tourDoneKey(""))).toBe("1");
  });

  it("does not auto-open again once done", () => {
    window.localStorage.setItem(tourDoneKey(""), "1");
    const { result } = renderHook(() => useTour());
    expect(result.current.open).toBe(false);
  });

  it("replays on request even after it was dismissed", () => {
    window.localStorage.setItem(tourDoneKey(""), "1");
    const { result } = renderHook(() => useTour());
    expect(result.current.open).toBe(false);

    act(() => requestTour());
    expect(result.current.open).toBe(true);
    expect(window.localStorage.getItem(tourDoneKey(""))).toBe("1");
  });

  it("scopes completion per identity", () => {
    markTourDone("user-a");
    expect(tourDone("user-a")).toBe(true);
    expect(tourDone("user-b")).toBe(false);
  });
});
