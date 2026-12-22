import { describe, expect, it } from "vitest";
import type { BoardDefinition } from "@/lib/api";
import { allowedViewModes, resolveViewMode } from "../boardViews";

const board = (allowed: string[]): BoardDefinition =>
  ({ id: "b1", allowed_views: allowed } as unknown as BoardDefinition);

describe("workload view mode", () => {
  it("is available even when the board does not list it", () => {
    expect(allowedViewModes(board(["kanban", "list"]))).toContain("workload");
    expect(resolveViewMode("workload", board(["kanban"]))).toBe("workload");
  });
});
