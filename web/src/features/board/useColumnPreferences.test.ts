import { act, renderHook } from "@testing-library/react";
import { beforeEach, describe, expect, it } from "vitest";
import {
  columnPreferenceKey,
  defaultColumnPreferences,
  readColumnPreferences,
  toggleColumn,
  writeColumnPreferences,
} from "./columnPreferences";
import { useColumnPreferences } from "./useColumnPreferences";

const keys = ["todo", "doing", "review"];

describe("useColumnPreferences per saved view", () => {
  beforeEach(() => window.localStorage.clear());

  it("switches to the active view, resets to the board default and keeps storage in sync", () => {
    const { result, rerender } = renderHook(
      ({ viewId }: { viewId: string | null }) => useColumnPreferences("board-1", "user-1", viewId, keys),
      { initialProps: { viewId: null as string | null } },
    );

    act(() => result.current.toggle("review"));
    expect(result.current.preferences.hidden).toEqual(["review"]);
    expect(readColumnPreferences(window.localStorage, "board-1", "user-1", keys).hidden).toEqual(["review"]);

    // Another tab saved an override for the view while it was open.
    writeColumnPreferences(
      window.localStorage,
      "board-1",
      "user-1",
      toggleColumn(defaultColumnPreferences(keys), "doing"),
      "view-1",
    );
    rerender({ viewId: "view-1" });
    expect(result.current.preferences.hidden).toEqual(["doing"]);

    act(() => result.current.toggle("todo"));
    expect(readColumnPreferences(window.localStorage, "board-1", "user-1", keys, "view-1").hidden).toEqual([
      "doing",
      "todo",
    ]);
    // The board default is untouched by a view edit.
    expect(readColumnPreferences(window.localStorage, "board-1", "user-1", keys).hidden).toEqual(["review"]);

    act(() => result.current.reset());
    expect(result.current.preferences.hidden).toEqual(["review"]);
    const raw = JSON.parse(window.localStorage.getItem(columnPreferenceKey("board-1", "user-1")) ?? "{}") as {
      views?: Record<string, unknown>;
    };
    expect(raw.views?.["view-1"]).toBeUndefined();

    rerender({ viewId: null });
    expect(result.current.preferences.hidden).toEqual(["review"]);
  });
});
