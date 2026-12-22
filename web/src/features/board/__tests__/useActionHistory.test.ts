import { act, renderHook } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { ACTION_HISTORY_TTL_MS } from "../actionHistory";
import { useActionHistory } from "../useActionHistory";

beforeEach(() => {
  vi.useFakeTimers();
});

afterEach(() => {
  vi.useRealTimers();
});

describe("useActionHistory", () => {
  it("expires entries on its timer", () => {
    const { result } = renderHook(() => useActionHistory("board-1"));
    act(() => result.current.push("bulk", "moved 2 cards"));
    expect(result.current.entries).toHaveLength(1);

    act(() => {
      vi.advanceTimersByTime(ACTION_HISTORY_TTL_MS + 1);
    });
    expect(result.current.entries).toHaveLength(0);
  });

  it("clears when the board changes", () => {
    const { result, rerender } = renderHook(({ boardId }) => useActionHistory(boardId), {
      initialProps: { boardId: "board-1" },
    });
    act(() => result.current.push("inline", "edited #7"));
    expect(result.current.entries).toHaveLength(1);

    rerender({ boardId: "board-2" });
    expect(result.current.entries).toHaveLength(0);
  });

  it("updates the conflict count of the matching entry", () => {
    const { result } = renderHook(() => useActionHistory("board-1"));
    act(() => result.current.push("bulk", "moved 2 cards"));
    act(() => result.current.recordConflicts("bulk", 1));
    expect(result.current.entries[0].conflicts).toBe(1);
  });
});
