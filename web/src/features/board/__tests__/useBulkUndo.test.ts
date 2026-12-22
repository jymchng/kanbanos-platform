import { act, renderHook } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import type { BulkUndoStep } from "../bulkActions";
import { BULK_UNDO_WINDOW_MS, useBulkUndo } from "../useBulkUndo";

const step: BulkUndoStep = { kind: "archive", cardId: "1", number: 1, title: "One" };

beforeEach(() => {
  vi.useFakeTimers();
});

afterEach(() => {
  vi.useRealTimers();
});

describe("useBulkUndo", () => {
  it("expires the offer", () => {
    const onUndo = vi.fn();
    const { result } = renderHook(() => useBulkUndo(onUndo));

    act(() => result.current.offerUndo([step]));
    expect(result.current.offer).not.toBeNull();

    act(() => {
      vi.advanceTimersByTime(BULK_UNDO_WINDOW_MS + 1);
    });
    expect(result.current.offer).toBeNull();

    act(() => result.current.undo());
    expect(onUndo).not.toHaveBeenCalled();
  });

  it("refuses an offer whose deadline passed before the timer fired", () => {
    const onUndo = vi.fn();
    const { result } = renderHook(() => useBulkUndo(onUndo));

    act(() => result.current.offerUndo([step]));
    act(() => vi.setSystemTime(Date.now() + BULK_UNDO_WINDOW_MS + 1));
    act(() => result.current.undo());
    expect(onUndo).not.toHaveBeenCalled();
  });

  it("cannot undo the same offer twice", () => {
    const onUndo = vi.fn();
    const { result } = renderHook(() => useBulkUndo(onUndo));

    act(() => result.current.offerUndo([step]));
    act(() => {
      result.current.undo();
      result.current.undo();
    });
    expect(onUndo).toHaveBeenCalledTimes(1);
  });

  it("ignores an empty successful subset", () => {
    const onUndo = vi.fn();
    const { result } = renderHook(() => useBulkUndo(onUndo));
    act(() => result.current.offerUndo([]));
    expect(result.current.offer).toBeNull();
  });
});
