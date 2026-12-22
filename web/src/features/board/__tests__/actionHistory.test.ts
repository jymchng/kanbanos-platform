import { describe, expect, it } from "vitest";
import {
  ACTION_HISTORY_LIMIT,
  ACTION_HISTORY_TTL_MS,
  makeHistoryEntry,
  nextHistoryExpiry,
  emptyHistoryFilters,
  filterActionHistory,
  pruneActionHistory,
  pushActionHistory,
  recordHistoryConflicts,
} from "../actionHistory";

describe("action history", () => {
  it("keeps newest first and caps the list", () => {
    let entries = [] as ReturnType<typeof makeHistoryEntry>[];
    for (let index = 1; index <= ACTION_HISTORY_LIMIT + 5; index += 1) {
      entries = pushActionHistory(entries, makeHistoryEntry("bulk", `action ${index}`, [], index));
    }
    expect(entries).toHaveLength(ACTION_HISTORY_LIMIT);
    expect(entries[0].label).toBe(`action ${ACTION_HISTORY_LIMIT + 5}`);
  });

  it("prunes entries after their window and reports the next expiry", () => {
    const now = 1_000;
    const entries = [makeHistoryEntry("bulk", "a", [], now), makeHistoryEntry("inline", "b", [], now + 5_000)];
    expect(nextHistoryExpiry(entries)).toBe(now + ACTION_HISTORY_TTL_MS);
    expect(pruneActionHistory(entries, now + ACTION_HISTORY_TTL_MS)).toHaveLength(1);
    expect(pruneActionHistory(entries, now + ACTION_HISTORY_TTL_MS + 5_000)).toHaveLength(0);
    expect(nextHistoryExpiry([])).toBeNull();
  });

  it("combines kind, conflict and text filters", () => {
    const cards = [{ id: "task-42", number: 42, title: "Payment retry" }];
    const entries = [
      { ...makeHistoryEntry("bulk", "Bulk moved cards", cards, 30), conflicts: 1 },
      { ...makeHistoryEntry("inline", "Inline edit #7", [{ id: "task-7", number: 7, title: "Login" }], 20), conflicts: 0 },
      { ...makeHistoryEntry("bulk", "Bulk archived cards", [], 10), conflicts: 0 },
    ];
    expect(filterActionHistory(entries, emptyHistoryFilters())).toHaveLength(3);
    expect(
      filterActionHistory(entries, { kind: "bulk", conflicts: "with", text: "payment" }).map(
        (entry) => entry.label,
      ),
    ).toEqual(["Bulk moved cards"]);
    expect(
      filterActionHistory(entries, { kind: "all", conflicts: "without", text: "#7" }).map(
        (entry) => entry.label,
      ),
    ).toEqual(["Inline edit #7"]);
    expect(filterActionHistory(entries, { kind: "inline", conflicts: "with", text: "" })).toHaveLength(0);
  });

  it("records conflicts on the newest entry of a kind", () => {
    const entries = [
      makeHistoryEntry("inline", "new inline", [], 10),
      makeHistoryEntry("bulk", "bulk", [], 5),
      makeHistoryEntry("inline", "old inline", [], 1),
    ];
    const updated = recordHistoryConflicts(entries, "inline", 2);
    expect(updated[0].conflicts).toBe(2);
    expect(updated[2].conflicts).toBe(0);
    expect(updated[1].conflicts).toBe(0);
  });
});
