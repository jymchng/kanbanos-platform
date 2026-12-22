import { describe, expect, it } from "vitest";
import type { BoardTemplate } from "./templates";
import {
  emptyTemplateQuery,
  filterTemplates,
  recentTemplates,
  templateCategories,
  templateHaystack,
} from "./templateSearch";

function template(overrides: Partial<BoardTemplate> & { id: string; name: string }): BoardTemplate {
  return {
    category: "Engineering",
    description: "A board",
    document: {
      format: "kanbanos.board/v1",
      board: {
        key: overrides.id,
        name: overrides.name,
        workflow_key: "software_dev",
        columns: [{ key: "backlog", label: "Backlog", state_keys: ["backlog"] }],
        allowed_views: ["kanban"],
      },
      saved_views: [],
    },
    ...overrides,
  };
}

const delivery = template({
  id: "delivery",
  name: "Delivery board",
  category: "Engineering",
  description: "Ships features from review to done.",
  document: {
    format: "kanbanos.board/v1",
    board: {
      key: "delivery",
      name: "Delivery",
      workflow_key: "software_dev",
      columns: [{ key: "review", label: "Code Review", state_keys: ["review"] }],
      allowed_views: ["kanban", "list"],
    },
    saved_views: [{ name: "Urgent", config: { version: 1, filters: { priorities: ["critical"] } } }],
  },
});
const support = template({
  id: "support",
  name: "Support queue",
  category: "Support",
  description: "Incoming requests.",
});
const bug = template({
  id: "bug",
  name: "Bug triage",
  category: "Quality",
  description: "Defects and regressions.",
});

describe("template filtering", () => {
  it("matches the name, description and column text", () => {
    const all = [delivery, support, bug];
    expect(filterTemplates(all, { ...emptyTemplateQuery(), text: "delivery" })).toEqual([delivery]);
    expect(filterTemplates(all, { ...emptyTemplateQuery(), text: "requests" })).toEqual([support]);
    expect(filterTemplates(all, { ...emptyTemplateQuery(), text: "code review" })).toEqual([delivery]);
    expect(filterTemplates(all, { ...emptyTemplateQuery(), text: "review" })).toEqual([delivery]);
    expect(filterTemplates(all, { ...emptyTemplateQuery(), text: "urgent" })).toEqual([delivery]);
    expect(templateHaystack(delivery)).toContain("review");
  });

  it("combines category and favorites filters", () => {
    const all = [delivery, support, bug];
    expect(filterTemplates(all, { ...emptyTemplateQuery(), category: "Quality" })).toEqual([bug]);
    expect(
      filterTemplates(all, { ...emptyTemplateQuery(), favoritesOnly: true, favoriteIds: ["support"] }),
    ).toEqual([support]);
    expect(
      filterTemplates(all, {
        ...emptyTemplateQuery(),
        text: "board",
        category: "Engineering",
        favoritesOnly: true,
        favoriteIds: ["delivery"],
      }),
    ).toEqual([delivery]);
  });

  it("returns an empty list when nothing matches", () => {
    expect(filterTemplates([delivery, support, bug], { ...emptyTemplateQuery(), text: "no such thing" })).toEqual(
      [],
    );
    expect(
      filterTemplates([delivery, support, bug], {
        ...emptyTemplateQuery(),
        category: "Engineering",
        favoritesOnly: true,
        favoriteIds: ["bug"],
      }),
    ).toEqual([]);
  });

  it("lists sorted categories and resolves recent ids", () => {
    const all = [delivery, support, bug];
    expect(templateCategories(all)).toEqual(["Engineering", "Quality", "Support"]);
    expect(recentTemplates(all, ["bug", "missing", "bug", "delivery"]).map((entry) => entry.id)).toEqual([
      "bug",
      "delivery",
    ]);
    expect(recentTemplates(all, ["bug", "support", "delivery"], 2).map((entry) => entry.id)).toEqual([
      "bug",
      "support",
    ]);
  });
});
