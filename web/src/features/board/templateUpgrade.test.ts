import { describe, expect, it } from "vitest";
import type { BoardExportDocument } from "@/lib/api";
import { CURRENT_TEMPLATE_VERSION, diffTemplateDocument, upgradeTemplateDocument } from "./templateUpgrade";

function baseDocument(): BoardExportDocument {
  return {
    format: "kanbanos.board",
    format_version: CURRENT_TEMPLATE_VERSION,
    exported_at: "2026-01-01T00:00:00Z",
    board: {
      key: "delivery",
      name: "Delivery",
      workflow_key: "software_dev",
      columns: [{ key: "backlog", label: "Backlog", state_keys: ["backlog"] }],
      swimlanes: { mode: "none" },
      wip: { behavior: "warn" },
      default_view: "kanban",
      allowed_views: ["kanban"],
    },
    saved_views: [
      { name: "Mine", view_type: "kanban", config: { version: 1, filters: {} }, sharing: "private" },
    ],
  };
}

function paths(document: BoardExportDocument, category: string): string[] {
  return diffTemplateDocument(document)
    .changes.filter((change) => change.category === category)
    .map((change) => change.path);
}

describe("template upgrade diff", () => {
  it("reports a current v2 document as unchanged", () => {
    const diff = diffTemplateDocument(baseDocument());
    expect(diff.status).toBe("current");
    expect(diff.changes).toEqual([]);
    expect(diff.counts).toEqual({ renamed: 0, dropped: 0, missing: 0, blocked: 0 });
  });

  it("shows a v1 document's version changes", () => {
    const document = baseDocument();
    document.format = "kanbanos.board/v1";
    delete document.format_version;

    const diff = diffTemplateDocument(document);
    expect(diff.status).toBe("upgrade");
    expect(diff.fromVersion).toBe(1);
    expect(paths(document, "renamed")).toContain("format");
    expect(paths(document, "missing")).toContain("format_version");
    expect(diff.changes.find((change) => change.path === "format_version")?.suggestion).toContain(
      "format_version: 2",
    );
  });

  it("lists dropped fields at every level", () => {
    const document = baseDocument();
    (document as unknown as Record<string, unknown>).legacy_top = true;
    (document.board as unknown as Record<string, unknown>).legacy_board = true;
    (document.board.columns[0] as unknown as Record<string, unknown>).legacy_column = true;
    (document.saved_views![0] as unknown as Record<string, unknown>).owner_id = "someone";

    const dropped = paths(document, "dropped");
    expect(dropped).toEqual(
      expect.arrayContaining([
        "legacy_top",
        "board.legacy_board",
        "board.columns[0].legacy_column",
        "saved_views[0].owner_id",
      ]),
    );
  });

  it("lists renamed fields with their replacement", () => {
    const document = baseDocument();
    (document.board as unknown as Record<string, unknown>).swimlanes_mode = "assignee";
    (document.board.columns[0] as unknown as Record<string, unknown>).stateKeys = ["backlog"];
    (document.saved_views![0] as unknown as Record<string, unknown>).shared_with_ids = ["u1"];

    const diff = diffTemplateDocument(document);
    const renamed = diff.changes.filter((change) => change.category === "renamed");
    expect(renamed.map((change) => change.path)).toEqual(
      expect.arrayContaining([
        "board.swimlanes_mode",
        "board.columns[0].stateKeys",
        "saved_views[0].shared_with_ids",
      ]),
    );
    expect(renamed.find((change) => change.path === "board.swimlanes_mode")?.replacement).toBe(
      "board.swimlanes.mode",
    );
    expect(renamed.find((change) => change.path === "board.columns[0].stateKeys")?.replacement).toBe(
      "board.columns[0].state_keys",
    );
    expect(renamed.every((change) => change.suggestion.includes("Move it to"))).toBe(true);
  });

  it("upgrades renames and drops without inventing missing values", () => {
    const document = baseDocument();
    document.format = "kanbanos.board/v1";
    delete document.format_version;
    (document.board as unknown as Record<string, unknown>).swimlanes_mode = "assignee";
    (document.board.columns[0] as unknown as Record<string, unknown>).stateKeys = ["backlog"];
    (document.board as unknown as Record<string, unknown>).legacy_board = true;

    const upgraded = upgradeTemplateDocument(document);
    expect(upgraded.format).toBe("kanbanos.board");
    expect(upgraded.format_version).toBe(CURRENT_TEMPLATE_VERSION);
    expect((upgraded.board as unknown as Record<string, unknown>).swimlanes_mode).toBeUndefined();
    expect(upgraded.board.swimlanes?.mode).toBe("assignee");
    expect((upgraded.board.columns[0] as unknown as Record<string, unknown>).stateKeys).toBeUndefined();
    expect(upgraded.board.columns[0].state_keys).toEqual(["backlog"]);
    expect((upgraded.board as unknown as Record<string, unknown>).legacy_board).toBeUndefined();
  });

  it("lists missing required fields with fixes", () => {
    const document = baseDocument();
    delete document.format_version;
    delete (document.board as unknown as Record<string, unknown>).workflow_key;

    const missing = diffTemplateDocument(document).changes.filter((change) => change.category === "missing");
    expect(missing.map((change) => change.path)).toEqual(
      expect.arrayContaining(["format_version", "board.workflow_key"]),
    );
    expect(missing.every((change) => change.suggestion.length > 0)).toBe(true);
  });

  it("blocks a future version instead of guessing", () => {
    const document = baseDocument();
    document.format_version = CURRENT_TEMPLATE_VERSION + 1;

    const diff = diffTemplateDocument(document);
    expect(diff.status).toBe("blocked");
    expect(diff.changes).toHaveLength(1);
    expect(diff.changes[0].category).toBe("blocked");
    expect(diff.changes[0].suggestion).toContain("Upgrade KanbanOS");
    expect(diff.counts.blocked).toBe(1);
  });
});
