import { describe, expect, it } from "vitest";
import { selectRange, toggleAllSelection, toggleSelection } from "../cardSelection";

describe("card selection", () => {
  it("toggles one card without mutating the input", () => {
    const first = new Set<string>();
    const second = toggleSelection(first, "a");
    expect([...first]).toEqual([]);
    expect([...second]).toEqual(["a"]);
    expect([...toggleSelection(second, "a")]).toEqual([]);
  });

  it("selects an inclusive range from the anchor", () => {
    const ordered = ["a", "b", "c", "d", "e"];
    expect([...selectRange(ordered, new Set(["x"]), "b", "d")]).toEqual(["x", "b", "c", "d"]);
    expect([...selectRange(ordered, new Set(), "d", "b")]).toEqual(["b", "c", "d"]);
    expect([...selectRange(ordered, new Set(), null, "c")]).toEqual(["c"]);
    expect([...selectRange(ordered, new Set(), "missing", "c")]).toEqual(["c"]);
  });

  it("selects all ids, or clears them when every one is selected", () => {
    const all = toggleAllSelection(new Set(["x"]), ["a", "b"]);
    expect([...all]).toEqual(["x", "a", "b"]);
    expect([...toggleAllSelection(all, ["a", "b"])]).toEqual(["x"]);
    expect([...toggleAllSelection(new Set(), [])]).toEqual([]);
  });
});
