import { beforeEach, describe, expect, it } from "vitest";
import {
  countActiveReviewFilters,
  emptyReviewFilters,
  filterReviewItems,
  matchesReviewFilters,
  newSavedReviewFilterId,
  readReviewFilterStore,
  ReviewFilters,
  sanitizeReviewFilters,
  writeReviewFilterStore,
} from "../reviewFilters";
import type { ReviewItem } from "../reviewHelpers";

function item(overrides: Partial<ReviewItem> = {}): ReviewItem {
  return {
    id: "task-1",
    number: 1,
    title: "Fix the login redirect",
    stateKey: "review",
    priority: "high",
    assigneeIds: [],
    origin: "board",
    ...overrides,
  };
}

const filters = (overrides: Partial<ReviewFilters> = {}): ReviewFilters => ({
  ...emptyReviewFilters(),
  ...overrides,
});

describe("review filters", () => {
  beforeEach(() => localStorage.clear());

  it("matches every filter group with AND semantics", () => {
    const subject = item({ requestedFromMe: true });
    expect(matchesReviewFilters(subject, filters())).toBe(true);
    expect(matchesReviewFilters(subject, filters({ requestedFromMe: true }))).toBe(true);
    expect(matchesReviewFilters(subject, filters({ requestedFromMe: true, stateKey: "review" }))).toBe(true);
    expect(matchesReviewFilters(subject, filters({ stateKey: "testing" }))).toBe(false);
    expect(matchesReviewFilters(subject, filters({ priority: "low" }))).toBe(false);
    expect(matchesReviewFilters(subject, filters({ text: "login" }))).toBe(true);
    expect(matchesReviewFilters(subject, filters({ text: "#1" }))).toBe(true);
    expect(matchesReviewFilters(subject, filters({ text: "missing" }))).toBe(false);
  });

  it("does not treat an unrequested item as requested from me", () => {
    const subject = item({ requestedFromMe: undefined });
    expect(matchesReviewFilters(subject, filters({ requestedFromMe: true }))).toBe(false);
  });

  it("filters a list without reordering it", () => {
    const items = [
      item({ id: "a", number: 1, requestedFromMe: true }),
      item({ id: "b", number: 2 }),
      item({ id: "c", number: 3, requestedFromMe: true }),
    ];
    const result = filterReviewItems(items, filters({ requestedFromMe: true }));
    expect(result.map((entry) => entry.id)).toEqual(["a", "c"]);
  });

  it("counts active filter groups", () => {
    expect(countActiveReviewFilters(filters())).toBe(0);
    expect(countActiveReviewFilters(filters({ text: "  " , requestedFromMe: true }))).toBe(1);
    expect(countActiveReviewFilters(filters({ text: "x", stateKey: "review", priority: "high", requestedFromMe: true }))).toBe(4);
  });

  it("sanitizes untrusted presets", () => {
    expect(sanitizeReviewFilters(null)).toEqual(emptyReviewFilters());
    expect(sanitizeReviewFilters({ text: 7, stateKey: "review", requestedFromMe: "yes" })).toEqual({
      text: "",
      stateKey: "review",
      priority: "",
      requestedFromMe: false,
    });
  });
});

describe("per-identity saved filter store", () => {
  beforeEach(() => localStorage.clear());

  it("round-trips presets and the last filter set", () => {
    const preset = {
      id: newSavedReviewFilterId(),
      name: "Requested from me",
      filters: filters({ requestedFromMe: true, text: "CI" }),
      created_at: new Date().toISOString(),
    };
    writeReviewFilterStore("user-1", { version: 1, saved: [preset], last: preset.filters });
    const store = readReviewFilterStore("user-1");
    expect(store.saved).toHaveLength(1);
    expect(store.saved[0].name).toBe("Requested from me");
    expect(store.saved[0].filters).toEqual(preset.filters);
    expect(store.last).toEqual(preset.filters);
  });

  it("keeps identities isolated", () => {
    writeReviewFilterStore("user-1", { version: 1, saved: [], last: filters({ text: "mine" }) });
    expect(readReviewFilterStore("user-2").last).toBeUndefined();
    expect(readReviewFilterStore("user-1").last?.text).toBe("mine");
  });

  it("falls back to an empty store for corrupt or missing data", () => {
    localStorage.setItem("kanbanos_review_filters:user-1", "{not json");
    expect(readReviewFilterStore("user-1")).toEqual({ version: 1, saved: [] });
    expect(readReviewFilterStore("nobody")).toEqual({ version: 1, saved: [] });
  });

  it("ignores malformed preset entries", () => {
    localStorage.setItem(
      "kanbanos_review_filters:user-1",
      JSON.stringify({ version: 1, saved: ["junk", { name: "ok", filters: { text: "x" } }] }),
    );
    const store = readReviewFilterStore("user-1");
    expect(store.saved).toHaveLength(1);
    expect(store.saved[0].name).toBe("ok");
    expect(store.saved[0].filters.text).toBe("x");
  });

  it("generates distinct ids", () => {
    expect(newSavedReviewFilterId()).not.toBe(newSavedReviewFilterId());
  });
});
