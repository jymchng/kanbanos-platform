// Side-by-side JSON diff for an incoming board template and its current-format
// interpretation. Rows are keyed by exact JSON path, unchanged runs collapse,
// and the change navigator keeps the active diff row in view via VirtualList.

import { useDeferredValue, useMemo, useState } from "react";
import type { BoardExportDocument } from "@/lib/api";
import { Badge } from "@/components/ui/Badge";
import { Button } from "@/components/ui/Button";
import { Input } from "@/components/ui/Input";
import { VirtualList } from "@/components/ui/VirtualList";
import { cn } from "@/components/ui/cn";
import {
  diffTemplateDocument,
  upgradeTemplateDocument,
  type TemplateUpgradeDiff,
} from "./templateUpgrade";
import { buildTemplateDiffReport, reportToJSON, reportToMarkdown } from "./templateDiffReport";

const CURRENT = 2;

export interface FlatJSONEntry {
  path: string;
  value: string;
}

/** Flattens a JSON value to leaf paths; empty objects/arrays stay one row. */
export function flattenJSON(value: unknown, path = "", out: FlatJSONEntry[] = []): FlatJSONEntry[] {
  if (Array.isArray(value)) {
    // Arrays of scalars are one field (state_keys, allowed_views); only
    // arrays of objects (columns, saved views) need per-index paths.
    if (value.length === 0 || value.every((entry) => entry === null || typeof entry !== "object")) {
      out.push({ path, value: JSON.stringify(value) });
    } else {
      value.forEach((entry, index) => flattenJSON(entry, `${path}[${index}]`, out));
    }
    return out;
  }
  if (value && typeof value === "object") {
    const entries = Object.entries(value as Record<string, unknown>);
    if (entries.length === 0) out.push({ path, value: "{}" });
    else for (const [key, entry] of entries) flattenJSON(entry, path ? `${path}.${key}` : key, out);
    return out;
  }
  out.push({ path, value: JSON.stringify(value) ?? "undefined" });
  return out;
}

export type DiffRowState =
  | "unchanged"
  | "changed"
  | "added"
  | "removed"
  | "renamed"
  | "dropped"
  | "missing";

export interface DiffRow {
  path: string;
  left?: string;
  right?: string;
  state: DiffRowState;
  /** Present on the old side of a rename. */
  renameTo?: string;
  /** Present on the new side of a rename. */
  renameFrom?: string;
}

/** Builds aligned rows for the incoming document and its upgraded shape. */
export function buildDiffRows(
  incoming: BoardExportDocument,
  current: BoardExportDocument,
  diff: TemplateUpgradeDiff = diffTemplateDocument(incoming),
): DiffRow[] {
  const left = new Map(flattenJSON(incoming).map((entry) => [entry.path, entry.value]));
  const right = new Map(flattenJSON(current).map((entry) => [entry.path, entry.value]));
  const paths = [...left.keys()];
  for (const path of right.keys()) if (!left.has(path)) paths.push(path);

  const renameTo = new Map<string, string>();
  const renameFrom = new Map<string, string>();
  const dropped = new Set<string>();
  const missing = new Set<string>();
  for (const change of diff.changes) {
    if (change.category === "renamed" && change.replacement && change.replacement !== change.path) {
      renameTo.set(change.path, change.replacement);
      renameFrom.set(change.replacement, change.path);
    }
    if (change.category === "dropped") dropped.add(change.path);
    if (change.category === "missing") missing.add(change.path);
  }
  for (const path of missing) if (!left.has(path) && !right.has(path)) paths.push(path);

  return paths.map((path) => {
    const leftValue = left.get(path);
    const rightValue = right.get(path);
    let state: DiffRowState;
    if (renameTo.has(path) || renameFrom.has(path)) state = "renamed";
    else if (dropped.has(path)) state = "dropped";
    else if (missing.has(path)) state = "missing";
    else if (leftValue !== undefined && rightValue !== undefined) {
      state = leftValue === rightValue ? "unchanged" : "changed";
    } else if (leftValue !== undefined) state = "removed";
    else state = "added";
    return {
      path,
      left: leftValue,
      right: rightValue,
      state,
      renameTo: renameTo.get(path),
      renameFrom: renameFrom.get(path),
    };
  });
}

export type DiffDisplayItem =
  | { kind: "row"; key: string; row: DiffRow }
  | { kind: "group"; key: string; rows: DiffRow[]; collapsed: boolean };

/** Collapses runs of unchanged rows (at least minRun) into one expandable row. */
export function groupDiffRows(
  rows: DiffRow[],
  expanded: Set<string>,
  minRun = 3,
): DiffDisplayItem[] {
  const items: DiffDisplayItem[] = [];
  for (let index = 0; index < rows.length; ) {
    const row = rows[index];
    if (row.state !== "unchanged") {
      items.push({ kind: "row", key: row.path, row });
      index++;
      continue;
    }
    let end = index;
    while (end < rows.length && rows[end].state === "unchanged") end++;
    const run = rows.slice(index, end);
    if (run.length >= minRun) {
      const key = `group:${run[0].path}..${run[run.length - 1].path}`;
      if (expanded.has(key)) {
        for (const entry of run) items.push({ kind: "row", key: entry.path, row: entry });
      } else {
        items.push({ kind: "group", key, rows: run, collapsed: true });
      }
    } else {
      for (const entry of run) items.push({ kind: "row", key: entry.path, row: entry });
    }
    index = end;
  }
  return items;
}

const STATE_CLASS: Record<DiffRowState, string> = {
  unchanged: "text-slate-500",
  changed: "border-amber-900/40 bg-amber-950/20 text-amber-100",
  added: "border-emerald-900/40 bg-emerald-950/20 text-emerald-100",
  removed: "border-red-900/40 bg-red-950/20 text-red-100",
  renamed: "border-amber-900/40 bg-amber-950/20 text-amber-100",
  dropped: "border-red-900/40 bg-red-950/20 text-red-100",
  missing: "border-blue-900/40 bg-blue-950/20 text-blue-100",
};

const STATE_BADGE: Record<DiffRowState, "slate" | "amber" | "green" | "red" | "blue"> = {
  unchanged: "slate",
  changed: "amber",
  added: "green",
  removed: "red",
  renamed: "amber",
  dropped: "red",
  missing: "blue",
};

function valueCell(row: DiffRow, side: "left" | "right"): string {
  const value = side === "left" ? row.left : row.right;
  if (value !== undefined) return value;
  if (side === "right" && row.renameTo) return `→ ${row.renameTo}`;
  if (side === "left" && row.renameFrom) return `← ${row.renameFrom}`;
  if (side === "right" && row.state === "dropped") return "(dropped)";
  if (side === "right" && row.state === "missing") return "(required)";
  if (side === "left" && row.state === "missing") return "∅ (missing)";
  return "∅";
}

async function copyText(text: string): Promise<boolean> {
  try {
    if (navigator.clipboard?.writeText) {
      await navigator.clipboard.writeText(text);
      return true;
    }
  } catch {
    // fall through
  }
  try {
    const area = document.createElement("textarea");
    area.value = text;
    area.style.position = "fixed";
    area.style.opacity = "0";
    document.body.appendChild(area);
    area.select();
    const copied = document.execCommand("copy");
    area.remove();
    return copied;
  } catch {
    return false;
  }
}

function downloadText(filename: string, text: string, mime: string): void {
  const blob = new Blob([text], { type: mime });
  const url = URL.createObjectURL(blob);
  const link = document.createElement("a");
  link.href = url;
  link.download = filename;
  document.body.appendChild(link);
  link.click();
  link.remove();
  URL.revokeObjectURL(url);
}

export interface TemplateDiffViewerProps {
  document: BoardExportDocument;
  className?: string;
}

export function TemplateDiffViewer({ document, className }: TemplateDiffViewerProps) {
  const [search, setSearch] = useState("");
  const deferredSearch = useDeferredValue(search);
  const [expanded, setExpanded] = useState<Set<string>>(() => new Set());
  const [activeChange, setActiveChange] = useState(-1);
  const [copied, setCopied] = useState<string | null>(null);
  const [exportCopied, setExportCopied] = useState<"markdown" | "json" | null>(null);

  const diff = useMemo(() => diffTemplateDocument(document), [document]);
  const current = useMemo(() => upgradeTemplateDocument(document), [document]);
  const rows = useMemo(() => buildDiffRows(document, current, diff), [document, current, diff]);
  const visibleRows = useMemo(() => {
    const needle = deferredSearch.trim().toLowerCase();
    return needle ? rows.filter((row) => row.path.toLowerCase().includes(needle)) : rows;
  }, [rows, deferredSearch]);
  const changes = useMemo(() => visibleRows.filter((row) => row.state !== "unchanged"), [visibleRows]);
  const activePath = activeChange >= 0 ? changes[Math.min(activeChange, changes.length - 1)]?.path : undefined;
  const items = useMemo(() => groupDiffRows(visibleRows, expanded), [visibleRows, expanded]);
  // Built from the displayed items: search-filtered, and unchanged rows that
  // are still collapsed are not part of the report.
  const report = useMemo(() => buildTemplateDiffReport(document, items, search), [document, items, search]);
  const activeIndex = useMemo(() => {
    if (!activePath) return undefined;
    return items.findIndex((item) =>
      item.kind === "row" ? item.row.path === activePath : item.rows.some((row) => row.path === activePath),
    );
  }, [items, activePath]);

  const move = (delta: number) => {
    if (changes.length === 0) return;
    const next = activeChange < 0 ? (delta > 0 ? 0 : changes.length - 1) : (activeChange + delta + changes.length) % changes.length;
    setActiveChange(next);
    const path = changes[next].path;
    const group = items.find((item) => item.kind === "group" && item.rows.some((row) => row.path === path));
    if (group && group.kind === "group" && group.collapsed) {
      setExpanded((currentExpanded) => new Set(currentExpanded).add(group.key));
    }
  };

  const onCopy = async (path: string) => {
    if (await copyText(path)) setCopied(path);
  };

  const reportText = (format: "markdown" | "json") =>
    format === "json" ? reportToJSON(report) : reportToMarkdown(report);

  const onCopyReport = async (format: "markdown" | "json") => {
    if (await copyText(reportText(format))) setExportCopied(format);
  };

  const onDownloadReport = (format: "markdown" | "json") => {
    if (format === "json") downloadText("template-diff.json", reportText("json"), "application/json");
    else downloadText("template-diff.md", reportText("markdown"), "text/markdown");
  };

  const renderItem = (item: DiffDisplayItem) => {
    if (item.kind === "group") {
      return (
        <button
          type="button"
          onClick={() =>
            setExpanded((currentExpanded) => {
              const next = new Set(currentExpanded);
              if (next.has(item.key)) next.delete(item.key);
              else next.add(item.key);
              return next;
            })
          }
          className="flex w-full items-center gap-2 border-b border-slate-800/70 px-2 py-1 text-left text-[11px] text-slate-500 hover:bg-slate-900/60"
        >
          <span aria-hidden="true">{item.collapsed ? "▸" : "▾"}</span>
          {item.collapsed ? "Show" : "Hide"} {item.rows.length} unchanged paths
          <span className="truncate font-mono text-slate-600">
            {item.rows[0].path} … {item.rows[item.rows.length - 1].path}
          </span>
        </button>
      );
    }
    const { row } = item;
    const active = row.path === activePath;
    return (
      <div
        data-path={row.path}
        className={cn(
          "grid grid-cols-[minmax(150px,1.1fr)_1fr_1fr] gap-2 border-b border-slate-800/60 px-2 py-1 text-[11px]",
          STATE_CLASS[row.state],
          active && "ring-1 ring-inset ring-indigo-500",
        )}
      >
        <div className="flex min-w-0 items-center gap-1">
          <button
            type="button"
            aria-label={`Copy JSON path ${row.path || "(root)"}`}
            title="Copy JSON path"
            onClick={() => void onCopy(row.path)}
            className="shrink-0 rounded px-0.5 text-slate-500 hover:bg-slate-800 hover:text-slate-200"
          >
            ⧉
          </button>
          <code className="truncate text-slate-300" title={row.path || "(root)"}>
            {row.path || "(root)"}
          </code>
          <Badge variant={STATE_BADGE[row.state]}>{row.state}</Badge>
          {copied === row.path ? <span className="text-emerald-400">copied</span> : null}
        </div>
        <code className="truncate" title={valueCell(row, "left")}>
          {valueCell(row, "left")}
        </code>
        <code className="truncate" title={valueCell(row, "right")}>
          {valueCell(row, "right")}
        </code>
      </div>
    );
  };

  return (
    <section aria-label="Template JSON diff" className={cn("space-y-2", className)}>
      <div className="flex flex-wrap items-center gap-2">
        <Input
          value={search}
          onChange={(event) => {
            setSearch(event.target.value);
            setActiveChange(-1);
          }}
          placeholder="Search JSON paths…"
          aria-label="Search JSON paths"
          className="w-full sm:w-56"
        />
        <span className="text-[11px] text-slate-500">
          {visibleRows.length} paths · {changes.length} changes
        </span>
        {expanded.size > 0 ? (
          <Button size="sm" variant="ghost" onClick={() => setExpanded(new Set())}>
            Collapse unchanged
          </Button>
        ) : null}
        <div className="ml-auto flex items-center gap-1">
          <Button size="sm" variant="outline" onClick={() => move(-1)} disabled={changes.length === 0}>
            Previous change
          </Button>
          <Button size="sm" variant="outline" onClick={() => move(1)} disabled={changes.length === 0}>
            Next change
          </Button>
          <span aria-live="polite" className="min-w-14 text-center text-[11px] text-slate-400">
            {changes.length === 0 || activeChange < 0 ? `0 / ${changes.length}` : `${activeChange + 1} / ${changes.length}`}
          </span>
        </div>
      </div>

      <div className="flex flex-wrap items-center gap-1.5">
        <span className="text-[10px] font-semibold uppercase tracking-wide text-slate-500">Export</span>
        <Button size="sm" variant="outline" aria-label="Copy Markdown report" onClick={() => void onCopyReport("markdown")}>
          Markdown ⧉
        </Button>
        <Button size="sm" variant="outline" aria-label="Download Markdown report" onClick={() => onDownloadReport("markdown")}>
          Markdown ↓
        </Button>
        <Button size="sm" variant="outline" aria-label="Copy JSON report" onClick={() => void onCopyReport("json")}>
          JSON ⧉
        </Button>
        <Button size="sm" variant="outline" aria-label="Download JSON report" onClick={() => onDownloadReport("json")}>
          JSON ↓
        </Button>
        {exportCopied ? <span className="text-[11px] text-emerald-400">{exportCopied} copied</span> : null}
      </div>

      <div className="grid grid-cols-[minmax(150px,1.1fr)_1fr_1fr] gap-2 border-b border-slate-700 px-2 pb-1 text-[10px] font-semibold uppercase tracking-wide text-slate-500">
        <span>JSON path</span>
        <span>Incoming</span>
        <span>Current (v{CURRENT})</span>
      </div>

      {visibleRows.length === 0 ? (
        <p className="px-2 py-6 text-center text-xs text-slate-500">No JSON path matches “{search}”.</p>
      ) : (
        <VirtualList
          items={items}
          getKey={(item) => item.key}
          renderItem={renderItem}
          estimateSize={30}
          overscan={8}
          activeIndex={activeIndex}
          className="h-[48vh] rounded border border-slate-800"
        />
      )}
    </section>
  );
}

