// Template gallery: curated exported board documents, searched and filtered
// by category/favorites, previewed through the same dry-run import the real
// import uses (so validation and conflicts are identical), with a one-click
// import that reuses the conflict flow.

import { useEffect, useMemo, useRef, useState, type KeyboardEvent as ReactKeyboardEvent } from "react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import {
  ApiError,
  getSessionIdentity,
  importBoardConfig,
  type BoardImportConflict,
  type BoardImportResult,
} from "@/lib/api";
import { Badge } from "@/components/ui/Badge";
import { Button } from "@/components/ui/Button";
import { Dialog } from "@/components/ui/Dialog";
import { EmptyState } from "@/components/ui/EmptyState";
import { ErrorState } from "@/components/ui/ErrorState";
import { Input } from "@/components/ui/Input";
import { Select } from "@/components/ui/Select";
import { Spinner } from "@/components/ui/Spinner";
import { cn } from "@/components/ui/cn";
import { BUILT_IN_BOARD_TEMPLATES, type BoardTemplate } from "./templates";
import {
  filterTemplates,
  recentTemplates,
  templateCategories,
  type TemplateQuery,
} from "./templateSearch";
import {
  readTemplatePreferences,
  recordTemplateUsed,
  toggleTemplateFavorite,
  writeTemplatePreferences,
  type TemplatePreferenceStorage,
} from "./templatePreferences";
import { diffTemplateDocument } from "./templateUpgrade";
import { TemplateDiffViewer } from "./TemplateDiffViewer";
import {
  clearSelectedHistory,
  clearTemplateDiffHistory,
  filterTemplateDiffHistory,
  pruneHistorySelection,
  readTemplateDiffHistory,
  recordTemplateDiff,
  reopenTemplateDiff,
  toggleHistorySelection,
  toggleTemplateDiffPin,
  writeTemplateDiffHistory,
  type TemplateDiffHistoryEntry,
  type TemplateDiffHistoryStorage,
} from "./templateDiffHistory";

export interface BoardTemplateGalleryProps {
  open: boolean;
  workspaceId: string;
  templates?: BoardTemplate[];
  /** Defaults to the signed-in identity; tests pass one explicitly. */
  identityId?: string;
  onClose: () => void;
  onImported?: (result: BoardImportResult) => void;
}

/** Short, human summary of a saved-view filter preset. */
export function presetSummary(config?: Record<string, unknown>): string {
  const filters = (config?.filters ?? {}) as Record<string, unknown>;
  const parts: string[] = [];
  if (typeof filters.text === "string" && filters.text.trim()) parts.push(`text: ${filters.text.trim()}`);
  for (const [key, label] of [
    ["typeKeys", "types"],
    ["priorities", "priority"],
    ["assigneeIds", "assignee"],
    ["tags", "tags"],
  ] as const) {
    const values = filters[key];
    if (Array.isArray(values) && values.length > 0) parts.push(`${label}: ${values.join(", ")}`);
  }
  if (filters.cancelled === "only") parts.push("cancelled only");
  if (filters.cancelled === "exclude") parts.push("active only");
  return parts.length > 0 ? parts.join(" · ") : "No filters";
}

/** History timestamps are validated on read, but render defensively anyway. */
function historyTime(timestamp: string): string {
  const date = new Date(timestamp);
  return Number.isNaN(date.getTime()) ? "unknown time" : date.toLocaleString();
}

function errorText(error: unknown): string {
  return error instanceof ApiError || error instanceof Error ? error.message : "Unexpected error";
}

function browserStorage(): TemplatePreferenceStorage | null {
  try {
    return typeof window !== "undefined" ? window.localStorage : null;
  } catch {
    return null;
  }
}

export function BoardTemplateGallery({
  open,
  workspaceId,
  templates = BUILT_IN_BOARD_TEMPLATES,
  identityId,
  onClose,
  onImported,
}: BoardTemplateGalleryProps) {
  const queryClient = useQueryClient();
  const storage = useMemo(browserStorage, []);
  const historyStorage = storage as TemplateDiffHistoryStorage | null;
  const userId = identityId ?? getSessionIdentity()?.id ?? "";
  const [preferences, setPreferences] = useState(() => readTemplatePreferences(storage, userId));
  const [diffHistory, setDiffHistory] = useState<TemplateDiffHistoryEntry[]>(
    () => readTemplateDiffHistory(historyStorage, userId).entries,
  );
  const [selectedId, setSelectedId] = useState<string | null>(templates[0]?.id ?? null);
  const [search, setSearch] = useState("");
  const [category, setCategory] = useState("all");
  const [favoritesOnly, setFavoritesOnly] = useState(false);
  const [conflict, setConflict] = useState<BoardImportConflict>("rename");
  const [diffOpen, setDiffOpen] = useState(false);
  const [historySearch, setHistorySearch] = useState("");
  const [historyPinnedOnly, setHistoryPinnedOnly] = useState(false);
  const [selectedHistory, setSelectedHistory] = useState<string[]>([]);
  const [historyClearConfirm, setHistoryClearConfirm] = useState<string[] | null>(null);
  const itemRefs = useRef(new Map<string, HTMLButtonElement>());

  useEffect(() => {
    if (!open) return;
    setPreferences(readTemplatePreferences(storage, userId));
    setDiffHistory(readTemplateDiffHistory(historyStorage, userId).entries);
  }, [open, storage, historyStorage, userId]);

  const categories = useMemo(() => templateCategories(templates), [templates]);
  const query: TemplateQuery = {
    text: search,
    category,
    favoritesOnly,
    favoriteIds: preferences.favorites,
  };
  const filtered = useMemo(() => filterTemplates(templates, query), [templates, search, category, favoritesOnly, preferences.favorites]);
  const recent = useMemo(
    () => (search.trim() === "" && category === "all" ? recentTemplates(templates, preferences.recent) : []),
    [templates, preferences.recent, search, category],
  );
  const selected = useMemo(
    () => filtered.find((template) => template.id === selectedId) ?? filtered[0] ?? null,
    [filtered, selectedId],
  );

  // Persist history from an effect: setState updaters must stay pure because
  // StrictMode may invoke them twice.
  useEffect(() => {
    writeTemplateDiffHistory(historyStorage, userId, diffHistory);
  }, [diffHistory, historyStorage, userId]);

  const visibleHistory = useMemo(
    () => filterTemplateDiffHistory(diffHistory, { query: historySearch, pinnedOnly: historyPinnedOnly }),
    [diffHistory, historySearch, historyPinnedOnly],
  );

  // A selection is a set of ids: reordering keeps it, eviction prunes it.
  useEffect(() => {
    setSelectedHistory((current) => pruneHistorySelection(current, diffHistory));
  }, [diffHistory]);

  const updatePreferences = (change: (current: typeof preferences) => typeof preferences) => {
    setPreferences((current) => {
      const next = change(current);
      writeTemplatePreferences(storage, userId, next);
      return next;
    });
  };

  const updateHistory = (change: (current: TemplateDiffHistoryEntry[]) => TemplateDiffHistoryEntry[]) => {
    setDiffHistory(change);
  };

  // Explicit user selection: record the view only when the person picks a
  // template, never when search/filtering changes the automatic selection.
  const selectTemplate = (template: BoardTemplate) => {
    setSelectedId(template.id);
    setDiffHistory((current) =>
      recordTemplateDiff(
        current,
        {
          templateId: template.id,
          templateName: template.name,
          version: template.document.format_version ?? 1,
        },
        new Date().toISOString(),
      ),
    );
  };

  const reopenHistory = (templateId: string) => {
    const result = reopenTemplateDiff(diffHistory, templateId, new Date().toISOString());
    if (!result.entry) return;
    // The entry may be hidden by the active search/category/favorites filters;
    // clear them so the selected template is the one that actually opens.
    clearFilters();
    setDiffHistory(result.history);
    setSelectedId(templateId);
    setDiffOpen(true);
  };

  const toggleAllVisibleHistory = () => {
    const allSelected =
      visibleHistory.length > 0 && visibleHistory.every((entry) => selectedHistory.includes(entry.templateId));
    setSelectedHistory((current) => {
      let next = current;
      for (const entry of visibleHistory) {
        const selected = next.includes(entry.templateId);
        if ((allSelected && selected) || (!allSelected && !selected)) {
          next = toggleHistorySelection(next, entry.templateId);
        }
      }
      return next;
    });
  };

  const confirmClearHistory = () => {
    const ids = historyClearConfirm ?? [];
    const next = clearSelectedHistory(diffHistory, ids);
    setDiffHistory(next);
    if (next.length === 0) clearTemplateDiffHistory(historyStorage, userId);
    else writeTemplateDiffHistory(historyStorage, userId, next);
    setSelectedHistory((current) => current.filter((id) => !ids.includes(id)));
    setHistoryClearConfirm(null);
  };

  const preview = useQuery({
    queryKey: ["board-template-preview", workspaceId, selected?.id, conflict],
    queryFn: () =>
      importBoardConfig({
        workspace_id: workspaceId,
        conflict,
        dry_run: true,
        document: selected!.document,
      }),
    enabled: open && workspaceId !== "" && selected !== null,
    retry: false,
  });

  const apply = useMutation({
    mutationFn: (template: BoardTemplate) =>
      importBoardConfig({
        workspace_id: workspaceId,
        conflict,
        dry_run: false,
        document: template.document,
      }),
    onSuccess: (result, template) => {
      updatePreferences((current) => recordTemplateUsed(current, template.id));
      void queryClient.invalidateQueries({ queryKey: ["boards", workspaceId] });
      onImported?.(result);
      onClose();
    },
  });

  const clearFilters = () => {
    setSearch("");
    setCategory("all");
    setFavoritesOnly(false);
  };

  const onListKeyDown = (event: ReactKeyboardEvent<HTMLUListElement>) => {
    if (filtered.length === 0) return;
    if (!["ArrowDown", "ArrowUp", "Home", "End"].includes(event.key)) return;
    event.preventDefault();
    const ids = filtered.map((template) => template.id);
    const current = Math.max(0, ids.indexOf(selected?.id ?? ids[0]));
    let next = current;
    if (event.key === "ArrowDown") next = (current + 1) % ids.length;
    if (event.key === "ArrowUp") next = (current - 1 + ids.length) % ids.length;
    if (event.key === "Home") next = 0;
    if (event.key === "End") next = ids.length - 1;
    setSelectedId(ids[next]);
    itemRefs.current.get(ids[next])?.focus();
  };

  const document = selected?.document;
  const activeId = selected?.id ?? null;
  const upgrade = useMemo(() => (document ? diffTemplateDocument(document) : null), [document]);

  return (
    <Dialog open={open} onClose={onClose} title="Board templates" widthClassName="max-w-5xl">
      {templates.length === 0 ? (
        <EmptyState title="No templates yet" description="Curated board templates will appear here." />
      ) : (
        <div className="space-y-3">
          <div className="flex flex-wrap items-center gap-2">
            <Input
              value={search}
              onChange={(event) => setSearch(event.target.value)}
              placeholder="Search name, description or columns…"
              aria-label="Search templates"
              className="w-full sm:w-64"
            />
            <Select
              value={category}
              onChange={(event) => setCategory(event.target.value)}
              aria-label="Template category"
              className="w-40"
            >
              <option value="all">All categories</option>
              {categories.map((entry) => (
                <option key={entry} value={entry}>
                  {entry}
                </option>
              ))}
            </Select>
            <Button
              variant={favoritesOnly ? "secondary" : "outline"}
              aria-pressed={favoritesOnly}
              onClick={() => setFavoritesOnly((value) => !value)}
            >
              ★ Favorites
              {preferences.favorites.length > 0 ? (
                <span className="rounded-full bg-slate-700 px-1.5 text-[10px] text-slate-200">
                  {preferences.favorites.length}
                </span>
              ) : null}
            </Button>
            {search || category !== "all" || favoritesOnly ? (
              <Button variant="ghost" onClick={clearFilters}>
                Clear
              </Button>
            ) : null}
          </div>

          {diffHistory.length > 0 ? (
            <div className="space-y-1.5 rounded border border-slate-800 bg-slate-950/40 px-2 py-1.5 text-[11px] text-slate-500">
              <div className="flex flex-wrap items-center gap-1.5">
                <span className="font-semibold uppercase tracking-wide">Recent diffs</span>
                <Input
                  value={historySearch}
                  onChange={(event) => setHistorySearch(event.target.value)}
                  placeholder="Search template or version…"
                  aria-label="Search diff history"
                  className="h-7 w-48 text-[11px]"
                />
                <Button
                  size="sm"
                  variant={historyPinnedOnly ? "secondary" : "ghost"}
                  aria-pressed={historyPinnedOnly}
                  onClick={() => setHistoryPinnedOnly((value) => !value)}
                >
                  ★ Pinned
                </Button>
                <label className="flex items-center gap-1">
                  <input
                    type="checkbox"
                    aria-label="Select all visible history entries"
                    checked={
                      visibleHistory.length > 0 &&
                      visibleHistory.every((entry) => selectedHistory.includes(entry.templateId))
                    }
                    onChange={toggleAllVisibleHistory}
                  />
                  All
                </label>
                <Button
                  size="sm"
                  variant="ghost"
                  disabled={selectedHistory.length === 0}
                  onClick={() => setHistoryClearConfirm(selectedHistory)}
                >
                  Clear selected ({selectedHistory.length})
                </Button>
                <Button
                  size="sm"
                  variant="ghost"
                  onClick={() => setHistoryClearConfirm(diffHistory.map((entry) => entry.templateId))}
                >
                  Clear all ({diffHistory.length})
                </Button>
              </div>

              {visibleHistory.length === 0 ? (
                <p role="status" className="px-1 text-slate-500">
                  No history entries match this filter.{" "}
                  <button
                    type="button"
                    className="underline underline-offset-2 hover:text-slate-300"
                    onClick={() => {
                      setHistorySearch("");
                      setHistoryPinnedOnly(false);
                    }}
                  >
                    Clear filters
                  </button>
                </p>
              ) : (
                <div className="flex flex-wrap items-center gap-1.5">
                  {visibleHistory.map((entry) => (
                    <span
                      key={entry.templateId}
                      className="inline-flex items-center overflow-hidden rounded-full border border-slate-700 bg-slate-900"
                    >
                      <input
                        type="checkbox"
                        aria-label={`Select ${entry.templateName} diff`}
                        checked={selectedHistory.includes(entry.templateId)}
                        onChange={() =>
                          setSelectedHistory((current) =>
                            toggleHistorySelection(current, entry.templateId),
                          )
                        }
                        className="ml-1.5"
                      />
                      <button
                        type="button"
                        onClick={() => reopenHistory(entry.templateId)}
                        title={`${entry.templateName} v${entry.version} · ${historyTime(entry.timestamp)}`}
                        className="px-2 py-0.5 text-slate-300 hover:text-slate-100"
                      >
                        {entry.templateName}
                        <span className="ml-1 text-slate-500">v{entry.version}</span>
                        <time dateTime={entry.timestamp} className="ml-1 text-slate-600">
                          {historyTime(entry.timestamp)}
                        </time>
                      </button>
                      <button
                        type="button"
                        aria-label={`${entry.pinned ? "Unpin" : "Pin"} ${entry.templateName} diff`}
                        aria-pressed={entry.pinned}
                        onClick={() =>
                          updateHistory((current) => toggleTemplateDiffPin(current, entry.templateId))
                        }
                        className="border-l border-slate-700/70 px-1.5 py-0.5 text-slate-500 hover:bg-slate-800 hover:text-amber-300"
                      >
                        {entry.pinned ? "★" : "☆"}
                      </button>
                    </span>
                  ))}
                </div>
              )}

              {historyClearConfirm ? (
                <div
                  role="alertdialog"
                  aria-label="Confirm clearing diff history"
                  className="flex flex-wrap items-center gap-2 rounded border border-red-900/60 bg-red-950/30 px-2 py-1.5 text-red-200"
                >
                  <span>
                    Remove {historyClearConfirm.length}{" "}
                    {historyClearConfirm.length === 1 ? "entry" : "entries"}? Pinned entries in the
                    selection are removed too.
                  </span>
                  <Button size="sm" variant="destructive" onClick={confirmClearHistory}>
                    Confirm clear
                  </Button>
                  <Button size="sm" variant="ghost" onClick={() => setHistoryClearConfirm(null)}>
                    Cancel
                  </Button>
                </div>
              ) : null}
            </div>
          ) : null}

          {recent.length > 0 ? (
            <div className="flex flex-wrap items-center gap-1.5 text-[11px] text-slate-500">
              <span className="font-semibold uppercase tracking-wide">Recently used</span>
              {recent.map((template) => (
                <button
                  key={template.id}
                  type="button"
                  onClick={() => setSelectedId(template.id)}
                  className="rounded-full border border-slate-700 bg-slate-900 px-2 py-0.5 text-slate-300 hover:border-slate-600 hover:text-slate-100"
                >
                  {template.name}
                </button>
              ))}
            </div>
          ) : null}

          <div className="grid gap-3 md:grid-cols-[minmax(200px,1fr)_2fr]">
            <div>
              {filtered.length === 0 ? (
                <EmptyState
                  title="No templates match"
                  description="Try a different search, category or favorites filter."
                  action={
                    <Button size="sm" variant="outline" onClick={clearFilters}>
                      Clear filters
                    </Button>
                  }
                />
              ) : (
                <ul
                  aria-label="Board templates"
                  onKeyDown={onListKeyDown}
                  className="space-y-1"
                >
                  {filtered.map((template) => {
                    const active = template.id === activeId;
                    const favorite = preferences.favorites.includes(template.id);
                    return (
                      <li key={template.id} className="flex items-stretch gap-1">
                        <button
                          ref={(node) => {
                            if (node) itemRefs.current.set(template.id, node);
                            else itemRefs.current.delete(template.id);
                          }}
                          type="button"
                          aria-label={`Preview ${template.name}`}
                          aria-pressed={active}
                          tabIndex={active ? 0 : -1}
                          onClick={() => selectTemplate(template)}
                          className={cn(
                            "min-w-0 flex-1 rounded border px-2.5 py-2 text-left transition-colors focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-indigo-500",
                            active
                              ? "border-indigo-700 bg-indigo-950/60"
                              : "border-slate-800 bg-slate-900/40 hover:border-slate-700 hover:bg-slate-900",
                          )}
                        >
                          <span className="flex min-w-0 items-center gap-1.5">
                            <span className="truncate text-sm text-slate-200">{template.name}</span>
                            <Badge variant="slate">{template.category}</Badge>
                          </span>
                          <span className="mt-0.5 block line-clamp-2 text-[11px] text-slate-500">
                            {template.description}
                          </span>
                        </button>
                        <button
                          type="button"
                          aria-label={favorite ? `Unfavorite ${template.name}` : `Favorite ${template.name}`}
                          aria-pressed={favorite}
                          title={favorite ? "Remove from favorites" : "Add to favorites"}
                          onClick={() =>
                            updatePreferences((current) => toggleTemplateFavorite(current, template.id))
                          }
                          className={cn(
                            "shrink-0 rounded border px-2 text-sm transition-colors focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-indigo-500",
                            favorite
                              ? "border-amber-700/60 bg-amber-500/10 text-amber-300"
                              : "border-slate-800 text-slate-500 hover:border-slate-700 hover:text-slate-200",
                          )}
                        >
                          {favorite ? "★" : "☆"}
                        </button>
                      </li>
                    );
                  })}
                </ul>
              )}
            </div>

            <section
              aria-label="Template preview"
              className="min-w-0 space-y-3 rounded border border-slate-800 bg-slate-950/40 p-3"
            >
              {!selected || !document ? (
                <EmptyState
                  title="Nothing to preview"
                  description={
                    templates.length === 0
                      ? "There are no templates yet."
                      : "No template matches the current filters."
                  }
                />
              ) : (
                <>
                  <div className="flex flex-wrap items-start gap-2">
                    <div className="min-w-0 flex-1">
                      <h3 className="truncate text-sm font-semibold text-slate-100">{document.board.name}</h3>
                      <p className="mt-0.5 text-xs text-slate-500">
                        {document.board.description || selected.description}
                      </p>
                    </div>
                    <Badge variant="slate">{selected.category}</Badge>
                    <Badge variant="slate">workflow {document.board.workflow_key}</Badge>
                  </div>

                  <div className="grid gap-3 sm:grid-cols-3">
                    <div>
                      <h4 className="mb-1 text-[10px] font-semibold uppercase tracking-wide text-slate-500">
                        Columns
                      </h4>
                      <ul className="space-y-0.5 text-[11px] text-slate-300">
                        {document.board.columns.map((column) => (
                          <li key={column.key} className="truncate">
                            <span className="font-mono text-slate-500">{column.key}</span> · {column.label}
                          </li>
                        ))}
                      </ul>
                    </div>
                    <div>
                      <h4 className="mb-1 text-[10px] font-semibold uppercase tracking-wide text-slate-500">Views</h4>
                      <p className="text-[11px] text-slate-300">
                        {(document.board.allowed_views ?? ["kanban"]).join(", ")}
                        <span className="block text-slate-500">
                          default: {document.board.default_view ?? "kanban"}
                        </span>
                      </p>
                    </div>
                    <div>
                      <h4 className="mb-1 text-[10px] font-semibold uppercase tracking-wide text-slate-500">
                        Presets ({document.saved_views?.length ?? 0})
                      </h4>
                      {document.saved_views?.length ? (
                        <ul className="space-y-0.5 text-[11px] text-slate-300">
                          {document.saved_views.map((view) => (
                            <li key={view.name} className="truncate" title={presetSummary(view.config)}>
                              {view.name} ·{" "}
                              <span className="text-slate-500">{presetSummary(view.config)}</span>
                            </li>
                          ))}
                        </ul>
                      ) : (
                        <p className="text-[11px] text-slate-500">No presets</p>
                      )}
                    </div>
                  </div>

                  <div className="rounded border border-slate-800 bg-slate-900/50 p-2">
                    <div className="mb-1 flex items-center gap-2">
                      <h4 className="text-[10px] font-semibold uppercase tracking-wide text-slate-500">
                        Import preview
                      </h4>
                      {preview.isFetching ? <Spinner className="h-3 w-3" /> : null}
                      {preview.data ? (
                        <Badge variant={preview.data.skipped > 0 ? "amber" : "green"}>
                          {preview.data.created} create · {preview.data.replaced} replace ·{" "}
                          {preview.data.renamed} rename · {preview.data.skipped} skip
                        </Badge>
                      ) : null}
                    </div>

                    {preview.data?.version ? (
                      <div className="mb-1 flex flex-wrap items-center gap-1.5">
                        <Badge
                          variant={preview.data.version.compatible ? (preview.data.version.upgraded ? "amber" : "slate") : "red"}
                        >
                          format v{preview.data.version.version} · {preview.data.version.status}
                        </Badge>
                        {preview.data.version.upgraded ? (
                          <span className="text-[11px] text-slate-500">
                            will upgrade to v{preview.data.version.current_version}
                          </span>
                        ) : null}
                      </div>
                    ) : null}
                    {preview.data?.version?.warnings?.length ? (
                      <ul role="status" className="mb-1 space-y-0.5 text-[11px] text-amber-300">
                        {preview.data.version.warnings.map((warning) => (
                          <li key={warning}>{warning}</li>
                        ))}
                      </ul>
                    ) : null}

                    {upgrade ? (
                      <div
                        aria-label="Upgrade preview"
                        className="mb-2 rounded border border-slate-800 bg-slate-950/60 p-2"
                      >
                        <div className="mb-1 flex flex-wrap items-center gap-1.5">
                          <h4 className="text-[10px] font-semibold uppercase tracking-wide text-slate-500">
                            Upgrade preview
                          </h4>
                          <Badge
                            variant={
                              upgrade.status === "blocked"
                                ? "red"
                                : upgrade.status === "upgrade"
                                  ? "amber"
                                  : "green"
                            }
                          >
                            v{upgrade.fromVersion} → v{upgrade.toVersion} · {upgrade.status}
                          </Badge>
                          {upgrade.changes.length > 0 ? (
                            <span className="text-[10px] text-slate-500">
                              {upgrade.counts.renamed} renamed · {upgrade.counts.dropped} dropped ·{" "}
                              {upgrade.counts.missing} missing
                            </span>
                          ) : null}
                        </div>
                        {upgrade.changes.length === 0 ? (
                          <p className="text-[11px] text-emerald-300">
                            This template already matches format v{upgrade.toVersion}.
                          </p>
                        ) : (
                          <ul className="space-y-1 text-[11px]">
                            {upgrade.changes.map((change, index) => (
                              <li
                                key={`${change.category}-${change.path}-${index}`}
                                className="flex flex-wrap items-baseline gap-1.5"
                              >
                                <Badge
                                  variant={
                                    change.category === "renamed"
                                      ? "blue"
                                      : change.category === "dropped"
                                        ? "amber"
                                        : "red"
                                  }
                                >
                                  {change.category}
                                </Badge>
                                <code className="text-slate-300">{change.path}</code>
                                {change.replacement && change.replacement !== change.path ? (
                                  <span className="text-slate-500">→ {change.replacement}</span>
                                ) : null}
                                <span className="text-slate-500">{change.suggestion}</span>
                              </li>
                            ))}
                          </ul>
                        )}
                      </div>
                    ) : null}

                    <details
                      open={diffOpen}
                      onToggle={(event) => setDiffOpen(event.currentTarget.open)}
                      className="mb-2 rounded border border-slate-800 bg-slate-950/40"
                    >
                      <summary className="cursor-pointer px-2 py-1 text-[10px] font-semibold uppercase tracking-wide text-slate-500 hover:text-slate-300">
                        Side-by-side JSON diff
                      </summary>
                      <div className="border-t border-slate-800 p-2">
                        <TemplateDiffViewer document={document} />
                      </div>
                    </details>

                    {!workspaceId ? (
                      <p className="text-xs text-amber-300">Choose a workspace before importing a template.</p>
                    ) : preview.isLoading ? (
                      <p className="flex items-center gap-2 text-xs text-slate-400">
                        <Spinner className="h-3 w-3" /> Validating template…
                      </p>
                    ) : preview.isError ? (
                      <ErrorState
                        title="Template could not be validated"
                        description={errorText(preview.error)}
                        onRetry={() => void preview.refetch()}
                      />
                    ) : (
                      <ul className="space-y-0.5 text-[11px]">
                        {(preview.data?.actions ?? []).map((action, index) => (
                          <li key={`${action.item}-${action.name}-${index}`} className="flex items-center gap-1.5">
                            <Badge
                              variant={
                                action.action === "create"
                                  ? "green"
                                  : action.action === "replace"
                                    ? "amber"
                                    : action.action === "rename"
                                      ? "blue"
                                      : "slate"
                              }
                            >
                              {action.action}
                            </Badge>
                            <span className="text-slate-300">{action.item}</span>
                            <span className="truncate font-mono text-slate-500">{action.name}</span>
                            {action.target && action.target !== action.name ? (
                              <span className="truncate text-slate-500">→ {action.target}</span>
                            ) : null}
                            {action.reason ? (
                              <span className="truncate text-slate-600">({action.reason})</span>
                            ) : null}
                          </li>
                        ))}
                      </ul>
                    )}
                  </div>

                  {apply.isError ? (
                    <p role="alert" className="text-xs text-red-400">
                      {errorText(apply.error)}
                    </p>
                  ) : null}

                  <div className="flex flex-wrap items-end justify-end gap-2 border-t border-slate-800 pt-2">
                    <label className="text-[11px] text-slate-400">
                      On conflict
                      <Select
                        className="ml-1 inline-block w-28"
                        value={conflict}
                        onChange={(event) => setConflict(event.target.value as BoardImportConflict)}
                        aria-label="Template import conflict strategy"
                      >
                        <option value="rename">Rename</option>
                        <option value="replace">Replace</option>
                        <option value="skip">Skip</option>
                      </Select>
                    </label>
                    <Button
                      variant="primary"
                      disabled={
                        !workspaceId ||
                        preview.isLoading ||
                        preview.isError ||
                        preview.data?.version?.compatible === false ||
                        apply.isPending
                      }
                      onClick={() => selected && apply.mutate(selected)}
                    >
                      {apply.isPending ? "Importing…" : "Use template"}
                    </Button>
                  </div>
                </>
              )}
            </section>
          </div>
        </div>
      )}
    </Dialog>
  );
}
