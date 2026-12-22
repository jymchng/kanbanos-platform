import { describe, expect, it } from "vitest";
import {
  clearColumnPreferences,
  columnPreferenceKey,
  defaultColumnPreferences,
  moveColumn,
  normalizeColumnPreferences,
  orderItems,
  readColumnPreferences,
  resetColumnPreferences,
  toggleColumn,
  visibleItems,
  writeColumnPreferences,
  type ColumnPreferenceStorage,
} from "./columnPreferences";

function memoryStorage(initial: Record<string, string> = {}): ColumnPreferenceStorage & { data: Record<string, string> } {
  const data = { ...initial };
  return {
    data,
    getItem: (key) => data[key] ?? null,
    setItem: (key, value) => {
      data[key] = value;
    },
    removeItem: (key) => {
      delete data[key];
    },
  };
}

const keys = ["todo", "doing", "review", "done"];

describe("column preference mutations", () => {
  it("toggles a column hidden and back", () => {
    let prefs = defaultColumnPreferences(keys);
    prefs = toggleColumn(prefs, "doing");
    expect(prefs.hidden).toEqual(["doing"]);
    prefs = toggleColumn(prefs, "doing");
    expect(prefs.hidden).toEqual([]);
  });

  it("ignores a key the board no longer has", () => {
    const prefs = defaultColumnPreferences(keys);
    expect(toggleColumn(prefs, "ghost")).toBe(prefs);
  });

  it("reorders one slot at a time and stops at the edges", () => {
    let prefs = defaultColumnPreferences(keys);
    prefs = moveColumn(prefs, "review", -1);
    expect(prefs.order).toEqual(["todo", "review", "doing", "done"]);
    prefs = moveColumn(prefs, "review", 1);
    expect(prefs.order).toEqual(["todo", "doing", "review", "done"]);
    expect(moveColumn(prefs, "todo", -1)).toBe(prefs);
    expect(moveColumn(prefs, "done", 1)).toBe(prefs);
  });

  it("resets to the board order with everything visible", () => {
    let prefs = defaultColumnPreferences(keys);
    prefs = moveColumn(toggleColumn(prefs, "done"), "done", -1);
    expect(resetColumnPreferences(keys)).toEqual({ version: 1, order: keys, hidden: [] });
  });

  it("orders and filters items together", () => {
    let prefs = defaultColumnPreferences(keys);
    prefs = moveColumn(toggleColumn(prefs, "doing"), "done", -1);
    expect(orderItems(keys, (key) => key, prefs)).toEqual(["todo", "doing", "done", "review"]);
    expect(visibleItems(keys, (key) => key, prefs)).toEqual(["todo", "done", "review"]);
  });
});

describe("column preference storage", () => {
  it("persists per board and identity", () => {
    const storage = memoryStorage();
    const prefs = toggleColumn(defaultColumnPreferences(keys), "review");
    writeColumnPreferences(storage, "board-1", "user-1", prefs);
    expect(readColumnPreferences(storage, "board-1", "user-1", keys)).toEqual(prefs);
    expect(readColumnPreferences(storage, "board-1", "user-2", keys)).toEqual(defaultColumnPreferences(keys));
    expect(readColumnPreferences(storage, "board-2", "user-1", keys)).toEqual(defaultColumnPreferences(keys));
    expect(storage.data[columnPreferenceKey("board-1", "user-1")]).toContain("review");
  });

  it("falls back to defaults on corrupt JSON", () => {
    const storage = memoryStorage({ [columnPreferenceKey("board-1", "user-1")]: "{not json" });
    expect(readColumnPreferences(storage, "board-1", "user-1", keys)).toEqual(defaultColumnPreferences(keys));
  });

  it("falls back on the wrong version or shape and keeps only known keys", () => {
    expect(normalizeColumnPreferences({ version: 99, order: keys, hidden: ["done"] }, keys)).toEqual(
      defaultColumnPreferences(keys),
    );
    expect(normalizeColumnPreferences({ version: 1, order: "nope", hidden: {} }, keys)).toEqual(
      defaultColumnPreferences(keys),
    );
    expect(
      normalizeColumnPreferences(
        { version: 1, order: ["done", "ghost"], hidden: ["ghost", "done"] },
        keys,
      ),
    ).toEqual({ version: 1, order: ["done", "todo", "doing", "review"], hidden: ["done"] });
  });

  it("appends columns added to the board after the preference was saved", () => {
    const stored = { version: 1, order: ["done", "todo"], hidden: ["todo"] };
    const expanded = normalizeColumnPreferences(stored, [...keys, "blocked"]);
    expect(expanded.order).toEqual(["done", "todo", "doing", "review", "blocked"]);
    expect(expanded.hidden).toEqual(["todo"]);
  });

  it("clears the stored entry on reset", () => {
    const storage = memoryStorage();
    writeColumnPreferences(storage, "board-1", "user-1", defaultColumnPreferences(keys));
    clearColumnPreferences(storage, "board-1", "user-1");
    expect(storage.data[columnPreferenceKey("board-1", "user-1")]).toBeUndefined();
  });

  it("does not throw when storage is unavailable", () => {
    expect(readColumnPreferences(null, "board-1", "user-1", keys)).toEqual(defaultColumnPreferences(keys));
    expect(() => writeColumnPreferences(null, "board-1", "user-1", defaultColumnPreferences(keys))).not.toThrow();
    expect(() => clearColumnPreferences(null, "board-1", "user-1")).not.toThrow();
  });
});
