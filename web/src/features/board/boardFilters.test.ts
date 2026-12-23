import { describe, expect, it } from "vitest";
import type { Card } from "@/lib/api";
import {
  emptyFilters,
  filtersFromSearchParams,
  filtersToSearchParams,
  matchesFilters,
  parseViewConfig,
  sanitizeFilters,
  serializeViewConfig,
  UNASSIGNED,
  type BoardFilters,
} from "./boardFilters";

function card(overrides: Partial<Card> = {}): Card {
  return {
    id: "card-1",
    number: 1,
    title: "A card",
    type_key: "task",
    state_key: "implementation",
    version: 1,
    ...overrides,
  };
}

function filters(overrides: Partial<BoardFilters> = {}): BoardFilters {
  return {
    text: "",
    typeKeys: [],
    priorities: [],
    assigneeIds: [],
    componentIds: [],
    fixVersionIds: [],
    tags: [],
    cancelled: "any",
    milestoneIds: [],
    ...overrides,
  };
}

describe("cancelled board filter", () => {
  it("keeps both active and cancelled cards by default", () => {
    expect(matchesFilters(card(), filters())).toBe(true);
    expect(matchesFilters(card({ cancelled_at: "2026-12-21T17:20:00Z" }), filters())).toBe(true);
  });

  it("selects only cancelled cards", () => {
    const cancelled = filters({ cancelled: "only" });
    expect(matchesFilters(card({ cancelled_at: "2026-12-21T17:20:00Z" }), cancelled)).toBe(true);
    expect(matchesFilters(card(), cancelled)).toBe(false);
  });

  it("excludes cancelled cards", () => {
    const active = filters({ cancelled: "exclude" });
    expect(matchesFilters(card(), active)).toBe(true);
    expect(matchesFilters(card({ cancelled_at: "2026-12-21T17:20:00Z" }), active)).toBe(false);
  });

  it("still ANDs with the other filter groups", () => {
    const only = filters({ cancelled: "only", typeKeys: ["bug"] });
    expect(matchesFilters(card({ type_key: "bug", cancelled_at: "2026-12-21T17:20:00Z" }), only)).toBe(true);
    expect(matchesFilters(card({ type_key: "task", cancelled_at: "2026-12-21T17:20:00Z" }), only)).toBe(false);
  });
});

describe("saved view persistence", () => {
  it("round-trips the cancelled filter through the saved-view config", () => {
    const saved = serializeViewConfig(filters({ cancelled: "only", priorities: ["high"] }));
    // What the API stores and returns after a reload is plain JSON.
    const reloaded = JSON.parse(JSON.stringify(saved)) as unknown;
    const restored = parseViewConfig(reloaded);
    expect(restored).not.toBeNull();
    expect(restored?.cancelled).toBe("only");
    expect(restored?.priorities).toEqual(["high"]);
  });

  it("sanitizes unknown or legacy values to 'any'", () => {
    expect(sanitizeFilters({ cancelled: "only" }).cancelled).toBe("only");
    expect(sanitizeFilters({ cancelled: "exclude" }).cancelled).toBe("exclude");
    expect(sanitizeFilters({ cancelled: "everything" }).cancelled).toBe("any");
    expect(sanitizeFilters({ text: "legacy view" }).cancelled).toBe("any");
  });

  it("round-trips through the shareable URL", () => {
    for (const cancelled of ["any", "only", "exclude"] as const) {
      const params = filtersToSearchParams(filters({ cancelled, tags: ["go"] }), "view-1");
      const restored = filtersFromSearchParams(params);
      expect(restored.cancelled).toBe(cancelled);
      expect(restored.tags).toEqual(["go"]);
      expect(params.get("view")).toBe("view-1");
    }
  });

  it("round-trips a preset id plus every filter group", () => {
    const original = filters({
      text: "login failure",
      typeKeys: ["bug", "task"],
      priorities: ["high", "critical"],
      assigneeIds: ["u1", UNASSIGNED],
      tags: ["go", "web"],
      cancelled: "exclude",
    });
    const params = filtersToSearchParams(original, "preset-9");
    expect(filtersFromSearchParams(params)).toEqual(original);
    expect(params.get("view")).toBe("preset-9");
  });
});

describe("milestone board filter", () => {
  it("matches only cards in the selected milestones", () => {
    const filters: BoardFilters = { ...emptyFilters(), milestoneIds: ["m1"] };
    expect(matchesFilters(card({ milestone_id: "m1" }), filters)).toBe(true);
    expect(matchesFilters(card({ milestone_id: "m2" }), filters)).toBe(false);
    expect(matchesFilters(card(), filters)).toBe(false);
  });

  it("round-trips through saved views and the shareable URL", () => {
    const filters: BoardFilters = { ...emptyFilters(), milestoneIds: ["m1", "m2"] };
    expect(parseViewConfig(serializeViewConfig(filters))?.milestoneIds).toEqual(["m1", "m2"]);
    const params = filtersToSearchParams(filters, null);
    expect(filtersFromSearchParams(params).milestoneIds).toEqual(["m1", "m2"]);
  });
});
