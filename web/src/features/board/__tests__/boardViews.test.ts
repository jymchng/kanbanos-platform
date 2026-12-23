import { describe, expect, it } from "vitest";
import type { BoardDefinition } from "@/lib/api";
import { allowedViewModes, readPresentation, resolveViewMode, writePresentation } from "../boardViews";

const board = (allowed: string[]): BoardDefinition =>
  ({ id: "b1", allowed_views: allowed } as unknown as BoardDefinition);

describe("workload view mode", () => {
  it("is available even when the board does not list it", () => {
    expect(allowedViewModes(board(["kanban", "list"]))).toContain("workload");
    expect(resolveViewMode("workload", board(["kanban"]))).toBe("workload");
  });
});

function memoryStorage() {
  const data = new Map<string, string>();
  return {
    getItem: (key: string) => data.get(key) ?? null,
    setItem: (key: string, value: string) => {
      data.set(key, value);
    },
  };
}

describe("presentation persistence", () => {
  it("remembers the view per board and identity", () => {
    const storage = memoryStorage();
    writePresentation("b1", "u1", "calendar", storage);
    expect(readPresentation("b1", "u1", storage)).toBe("calendar");
    expect(readPresentation("b1", "u2", storage)).toBeNull();
    expect(readPresentation("b2", "u1", storage)).toBeNull();
  });

  it("ignores unknown stored values", () => {
    const storage = memoryStorage();
    storage.setItem("kanbanos_board_presentation:b1:u1", "spreadsheet");
    expect(readPresentation("b1", "u1", storage)).toBeNull();
  });
});
