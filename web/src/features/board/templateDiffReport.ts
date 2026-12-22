// Exportable template diff reports. Rows come from the viewer's current
// display items, so the report matches the on-screen search filter and leaves
// out unchanged rows that are still collapsed.

import type { BoardExportDocument } from "@/lib/api";
import { diffTemplateDocument } from "./templateUpgrade";
import type { DiffDisplayItem, DiffRow } from "./TemplateDiffViewer";

export const DIFF_REPORT_FORMAT = "kanbanos.template-diff-report/v1";

export interface TemplateDiffReportRow {
  path: string;
  state: DiffRow["state"];
  incoming?: string;
  current?: string;
  replacement?: string;
  suggestion?: string;
}

export interface TemplateDiffReport {
  format: typeof DIFF_REPORT_FORMAT;
  version: {
    from: number;
    to: number;
    status: string;
  };
  warnings: string[];
  search: string;
  summary: {
    paths: number;
    changes: number;
    renamed: number;
    dropped: number;
    missing: number;
    blocked: number;
  };
  rows: TemplateDiffReportRow[];
}

/** The rows actually shown: collapsed unchanged groups contribute nothing. */
export function reportRows(items: DiffDisplayItem[]): DiffRow[] {
  return items.flatMap((item) => (item.kind === "row" ? [item.row] : []));
}

export function buildTemplateDiffReport(
  document: BoardExportDocument,
  items: DiffDisplayItem[],
  search: string,
): TemplateDiffReport {
  const diff = diffTemplateDocument(document);
  const rows = reportRows(items);
  const changes = diff.changes;
  const warnings: string[] = [];
  if (diff.fromVersion !== diff.toVersion) {
    warnings.push(`Template format v${diff.fromVersion} will be read as v${diff.toVersion}.`);
  }
  for (const change of changes) {
    if (change.category === "blocked" || change.category === "missing") warnings.push(change.detail);
  }

  const reportRowsWithFixes = rows.map((row): TemplateDiffReportRow => {
    const change =
      changes.find((entry) => entry.path === row.path) ??
      changes.find((entry) => entry.replacement === row.path);
    return {
      path: row.path,
      state: row.state,
      incoming: row.left,
      current: row.right,
      replacement: change?.replacement,
      suggestion: change?.suggestion,
    };
  });

  return {
    format: DIFF_REPORT_FORMAT,
    version: { from: diff.fromVersion, to: diff.toVersion, status: diff.status },
    warnings,
    search,
    summary: {
      paths: reportRowsWithFixes.length,
      changes: reportRowsWithFixes.filter((row) => row.state !== "unchanged").length,
      renamed: changes.filter((change) => change.category === "renamed").length,
      dropped: changes.filter((change) => change.category === "dropped").length,
      missing: changes.filter((change) => change.category === "missing").length,
      blocked: changes.filter((change) => change.category === "blocked").length,
    },
    rows: reportRowsWithFixes,
  };
}

export function reportToJSON(report: TemplateDiffReport): string {
  return `${JSON.stringify(report, null, 2)}\n`;
}

export function markdownCell(value: string | undefined): string {
  if (value === undefined || value === "") return "—";
  // Escape backslashes before the pipe escape, or a value ending in "\"
  // would turn "\|" into an escaped backslash and break the table cell.
  return value.replace(/\\/g, "\\\\").replace(/\|/g, "\\|").replace(/\r?\n/g, " ");
}

export function reportToMarkdown(report: TemplateDiffReport): string {
  const lines: string[] = [
    "# Template diff report",
    "",
    `- Format: \`${report.format}\``,
    `- Version: v${report.version.from} → v${report.version.to} (${report.version.status})`,
    `- Search: ${report.search.trim() ? `\`${report.search.trim()}\`` : "none"}`,
    `- Paths exported: ${report.summary.paths} (${report.summary.changes} changes)`,
    "",
    "## Warnings",
    "",
    ...(report.warnings.length > 0 ? report.warnings.map((warning) => `- ${warning}`) : ["None."]),
    "",
    "## Paths",
    "",
    "| Path | State | Incoming | Current | Suggested fix |",
    "| --- | --- | --- | --- | --- |",
  ];
  for (const row of report.rows) {
    lines.push(
      `| \`${markdownCell(row.path || "(root)")}\` | ${row.state} | ${markdownCell(row.incoming)} | ${markdownCell(row.current)} | ${markdownCell(row.suggestion)} |`,
    );
  }
  lines.push("");
  return lines.join("\n");
}
