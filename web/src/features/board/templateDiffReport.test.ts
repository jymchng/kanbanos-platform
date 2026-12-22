import { describe, expect, it } from "vitest";
import type { BoardExportDocument } from "@/lib/api";
import { buildDiffRows, groupDiffRows } from "./TemplateDiffViewer";
import { upgradeTemplateDocument } from "./templateUpgrade";
import { buildTemplateDiffReport, DIFF_REPORT_FORMAT, markdownCell, reportToJSON, reportToMarkdown, reportRows } from "./templateDiffReport";

function incoming(): BoardExportDocument {
  return {
    format: "kanbanos.board/v1",
    board: {
      key: "delivery",
      name: "Delivery",
      description: "A board",
      workflow_key: "software_dev",
      columns: [{ key: "backlog", label: "Backlog", state_keys: ["backlog"], stateKeys: ["backlog"] } as never],
      swimlanes_mode: "assignee",
      legacy_board: true,
    } as never,
    saved_views: [{ name: "Mine", view_type: "kanban", config: { version: 1, filters: {} }, sharing: "private" }],
  };
}

function displayItems(document: BoardExportDocument, expanded = new Set<string>()) {
  const rows = buildDiffRows(document, upgradeTemplateDocument(document));
  return groupDiffRows(rows, expanded);
}

describe("template diff report", () => {
  it("serializes version, warnings, paths and fixes as JSON", () => {
    const document = incoming();
    const items = displayItems(document);
    const report = buildTemplateDiffReport(document, items, "");
    const parsed = JSON.parse(reportToJSON(report)) as typeof report;

    expect(parsed.format).toBe(DIFF_REPORT_FORMAT);
    expect(parsed.version).toEqual({ from: 1, to: 2, status: "upgrade" });
    expect(parsed.warnings.join(" ")).toContain("v1");
    expect(parsed.warnings.join(" ")).toContain("format_version");
    expect(parsed.summary.paths).toBe(reportRows(items).length);
    expect(parsed.summary.changes).toBeGreaterThan(0);
    expect(parsed.summary.renamed).toBeGreaterThan(0);
    expect(parsed.summary.dropped).toBeGreaterThan(0);
    expect(parsed.summary.missing).toBeGreaterThan(0);

    const renamed = parsed.rows.find((row) => row.path === "board.swimlanes_mode");
    expect(renamed?.replacement).toBe("board.swimlanes.mode");
    expect(renamed?.suggestion).toContain("board.swimlanes.mode");
    expect(parsed.rows.find((row) => row.path === "board.legacy_board")?.state).toBe("dropped");
    expect(parsed.rows.find((row) => row.path === "format_version")?.state).toBe("missing");
    expect(reportToJSON(report).endsWith("\n")).toBe(true);
  });

  it("renders the same report as a Markdown table", () => {
    const document = incoming();
    const items = displayItems(document);
    const markdown = reportToMarkdown(buildTemplateDiffReport(document, items, "swimlanes"));

    expect(markdown).toContain("# Template diff report");
    expect(markdown).toContain("Version: v1 → v2 (upgrade)");
    expect(markdown).toContain("Search: `swimlanes`");
    expect(markdown).toContain("## Warnings");
    expect(markdown).toContain("| Path | State | Incoming | Current | Suggested fix |");
    expect(markdown).toContain("`board.swimlanes_mode`");
    expect(markdown).toContain("Move it to board.swimlanes.mode.");
    expect(markdown).not.toContain("`board.name`");
  });

  it("escapes backslashes before pipes in Markdown cells", () => {
    expect(markdownCell("C:\\temp|notes")).toBe("C:\\\\temp\\|notes");
  });

  it("omits collapsed unchanged paths and includes them once expanded", () => {
    const document = incoming();
    const collapsedItems = displayItems(document);
    const collapsedReport = buildTemplateDiffReport(document, collapsedItems, "");
    const group = collapsedItems.find((item) => item.kind === "group");
    expect(group?.kind).toBe("group");
    if (group?.kind !== "group") return;

    const collapsedPaths = new Set(collapsedReport.rows.map((row) => row.path));
    expect(group.rows.some((row) => collapsedPaths.has(row.path))).toBe(false);

    const expandedReport = buildTemplateDiffReport(document, displayItems(document, new Set([group.key])), "");
    expect(expandedReport.summary.paths).toBeGreaterThan(collapsedReport.summary.paths);
    expect(expandedReport.rows.some((row) => group.rows.some((entry) => entry.path === row.path))).toBe(true);
  });

  it("exports only the filtered rows on screen", () => {
    const document = incoming();
    const allRows = buildDiffRows(document, upgradeTemplateDocument(document));
    const filtered = allRows.filter((row) => row.path.toLowerCase().includes("swimlanes"));
    const report = buildTemplateDiffReport(document, groupDiffRows(filtered, new Set()), "swimlanes");
    expect(report.rows.every((row) => row.path.toLowerCase().includes("swimlanes"))).toBe(true);
    expect(report.rows.map((row) => row.path)).toEqual(
      expect.arrayContaining(["board.swimlanes_mode", "board.swimlanes.mode"]),
    );
  });
});
