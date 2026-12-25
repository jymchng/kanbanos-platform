import { useEffect, useMemo, useRef, useState, type ReactNode } from "react";
import { useSearchParams } from "react-router-dom";
import { useQueryClient } from "@tanstack/react-query";
import { Badge, priorityVariant, stateVariant } from "@/components/ui/Badge";
import { Button } from "@/components/ui/Button";
import { Card } from "@/components/ui/Card";
import { EmptyState } from "@/components/ui/EmptyState";
import { ErrorState } from "@/components/ui/ErrorState";
import { Input } from "@/components/ui/Input";
import { Select } from "@/components/ui/Select";
import { SkeletonList } from "@/components/ui/Skeleton";
import { VirtualList } from "@/components/ui/VirtualList";
import { cn } from "@/components/ui/cn";
import { formatDateTime, formatNumber, formatRelative, initialsOf } from "@/lib/format";
import { getTask } from "@/lib/api";
import { getPrefetchBudget } from "@/lib/prefetchBudget";
import { useListPrefetch } from "@/lib/useListPrefetch";
import { moveReviewIndex, ReviewAction, ReviewItem } from "./reviewHelpers";
import {
  countActiveReviewFilters,
  emptyReviewFilters,
  filterReviewItems,
  newSavedReviewFilterId,
  readReviewFilterStore,
  ReviewFilters,
  writeReviewFilterStore,
} from "./reviewFilters";
import { ReviewActionDialog } from "./ReviewActionDialog";
import { BulkVerdictDialog } from "./BulkVerdictDialog";

export interface ReviewQueueProps {
  items: ReviewItem[];
  identityId: string;
  nameOf: (id: string) => string;
  onOpenTask: (taskId: string) => void;
  queueLoading?: boolean;
  queueError?: unknown;
  onRetryQueue?: () => void;
}

const SHORTCUTS: Array<{ keys: string; label: string }> = [
  { keys: "j / k", label: "next / previous" },
  { keys: "↑ / ↓", label: "same" },
  { keys: "a", label: "approve" },
  { keys: "r", label: "request changes" },
  { keys: "x", label: "select" },
  { keys: "b", label: "bulk verdict" },
  { keys: "/", label: "filter" },
  { keys: "Enter", label: "open task" },
  { keys: "Esc", label: "clear" },
];

function Kbd({ children }: { children: ReactNode }) {
  return (
    <kbd className="rounded border border-slate-700 bg-slate-900 px-1 font-mono text-[10px] text-slate-300">
      {children}
    </kbd>
  );
}

function errorMessage(error: unknown): string | undefined {
  if (error instanceof Error) return error.message;
  return undefined;
}

const reviewItemKey = (item: ReviewItem) => item.id;

type QueueDialog =
  | { kind: "single"; item: ReviewItem; action: ReviewAction }
  | { kind: "bulk" }
  | null;

export function ReviewQueue({
  items,
  identityId,
  nameOf,
  onOpenTask,
  queueLoading = false,
  queueError,
  onRetryQueue,
}: ReviewQueueProps) {
  const [searchParams, setSearchParams] = useSearchParams();
  const deepLinkTaskId = searchParams.get("task") ?? "";
  const queryClient = useQueryClient();
  const listIntent = useListPrefetch((taskId) => {
    void getPrefetchBudget(queryClient).prefetch({
      queryKey: ["task", taskId],
      queryFn: ({ signal }) => getTask(taskId, signal),
    });
  });

  const initialStore = useMemo(() => readReviewFilterStore(identityId), [identityId]);
  const [filters, setFiltersState] = useState<ReviewFilters>(() => initialStore.last ?? emptyReviewFilters());
  const [savedStore, setSavedStore] = useState(initialStore);
  const [activeSavedId, setActiveSavedId] = useState("");
  const [savingName, setSavingName] = useState<string | null>(null);
  const [focusedIndex, setFocusedIndex] = useState(0);
  // Bumped whenever roving focus is requested, so a request for the index
  // that is already focused still runs the focus effect.
  const [focusRequest, setFocusRequest] = useState(0);
  const [selectedIds, setSelectedIds] = useState<Set<string>>(new Set());
  const [dialog, setDialog] = useState<QueueDialog>(null);

  const searchRef = useRef<HTMLInputElement>(null);
  const rowRefs = useRef<Array<HTMLDivElement | null>>([]);
  const pendingRowFocus = useRef<number | null>(null);
  const selectAllRef = useRef<HTMLInputElement>(null);
  const deepLinkHandled = useRef("");

  const filtered = useMemo(() => filterReviewItems(items, filters), [items, filters]);
  const focusedItem = filtered[focusedIndex];
  const allVisibleSelected = filtered.length > 0 && filtered.every((item) => selectedIds.has(item.id));
  const someVisibleSelected = filtered.some((item) => selectedIds.has(item.id));

  const stateOptions = useMemo(() => Array.from(new Set(items.map((item) => item.stateKey))).sort(), [items]);
  const priorityOptions = useMemo(
    () => Array.from(new Set(items.map((item) => item.priority ?? "").filter(Boolean))).sort(),
    [items],
  );
  const requestedCount = useMemo(() => items.filter((item) => item.requestedFromMe).length, [items]);
  const activeFilterCount = countActiveReviewFilters(filters);

  // Persist the last filter set per identity; presets are saved explicitly.
  const persist = (updater: (store: typeof savedStore) => typeof savedStore) => {
    setSavedStore((current) => {
      const next = updater(current);
      writeReviewFilterStore(identityId, next);
      return next;
    });
  };

  const setFilters = (next: ReviewFilters) => {
    setFiltersState(next);
    setActiveSavedId("");
    persist((store) => ({ ...store, last: next }));
  };

  const clearDeepLink = () => {
    if (!deepLinkTaskId) return;
    const next = new URLSearchParams(searchParams);
    next.delete("task");
    setSearchParams(next, { replace: true });
    deepLinkHandled.current = "";
  };

  // A notification deep link lands on its queue item: reset filters if they
  // hide it, then focus and scroll it into view once.
  useEffect(() => {
    if (!deepLinkTaskId || items.length === 0 || deepLinkHandled.current === deepLinkTaskId) return;
    deepLinkHandled.current = deepLinkTaskId;
    let index = filtered.findIndex((item) => item.id === deepLinkTaskId);
    if (index === -1) {
      setFiltersState(emptyReviewFilters());
      index = items.findIndex((item) => item.id === deepLinkTaskId);
    }
    if (index === -1) return;
    pendingRowFocus.current = index;
    setFocusRequest((version) => version + 1);
    setFocusedIndex(index);
    // jsdom (tests) has no scrollIntoView; VirtualList scrolls the active row.
  }, [deepLinkTaskId, items, filtered]);

  useEffect(() => {
    setFocusedIndex((current) => Math.min(current, Math.max(0, filtered.length - 1)));
  }, [filtered.length]);

  // A checkbox can only show the "some visible rows selected" state through
  // the DOM property.
  useEffect(() => {
    if (selectAllRef.current) {
      selectAllRef.current.indeterminate = someVisibleSelected && !allVisibleSelected;
    }
  }, [someVisibleSelected, allVisibleSelected]);

  // Land keyboard focus on the first row so j/k work immediately, without
  // stealing focus when the queue is embedded next to other controls.
  useEffect(() => {
    if (pendingRowFocus.current !== null) return;
    if (document.activeElement === document.body) rowRefs.current[0]?.focus();
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, []);

  // Roving focus: after a keyboard move or deep link, focus the target row once
  // VirtualList has mounted it (it may be outside the rendered window).
  useEffect(() => {
    const target = pendingRowFocus.current;
    if (target === null) return;
    const node = rowRefs.current[target];
    if (!node) return;
    pendingRowFocus.current = null;
    node.focus();
  }, [focusRequest, filtered.length]);

  const toggleSelect = (id: string) => {
    setSelectedIds((current) => {
      const next = new Set(current);
      if (next.has(id)) next.delete(id);
      else next.add(id);
      return next;
    });
  };

  const toggleSelectAllVisible = () => {
    setSelectedIds((current) => {
      const next = new Set(current);
      if (allVisibleSelected) {
        for (const item of filtered) next.delete(item.id);
      } else {
        for (const item of filtered) next.add(item.id);
      }
      return next;
    });
  };

  const moveFocus = (delta: number) => {
    const next = moveReviewIndex(focusedIndex, filtered.length, delta);
    pendingRowFocus.current = next;
    setFocusRequest((version) => version + 1);
    setFocusedIndex(next);
  };

  // Global shortcuts stay out of text fields, dialogs and modified key combos.
  useEffect(() => {
    const onKeyDown = (event: KeyboardEvent) => {
      if (event.defaultPrevented || event.metaKey || event.ctrlKey || event.altKey) return;
      if (dialog) return;
      const target = event.target as HTMLElement | null;
      const tag = target?.tagName.toLowerCase();
      const inputType = tag === "input" ? (target as HTMLInputElement).type : "";
      const isTextField =
        tag === "textarea" ||
        tag === "select" ||
        (tag === "input" && !["checkbox", "radio", "button", "submit"].includes(inputType)) ||
        target?.isContentEditable === true;

      if (event.key === "Escape") {
        if (isTextField) {
          target?.blur();
          return;
        }
        if (selectedIds.size > 0) {
          setSelectedIds(new Set());
          return;
        }
        clearDeepLink();
        return;
      }
      if (isTextField) return;

      switch (event.key) {
        case "j":
        case "ArrowDown":
          event.preventDefault();
          moveFocus(1);
          break;
        case "k":
        case "ArrowUp":
          event.preventDefault();
          moveFocus(-1);
          break;
        case "/":
          event.preventDefault();
          searchRef.current?.focus();
          break;
        case "a":
          if (focusedItem) {
            // The dialog autofocuses the summary; stop the key from typing "a".
            event.preventDefault();
            setDialog({ kind: "single", item: focusedItem, action: "approve" });
          }
          break;
        case "r":
          if (focusedItem) {
            event.preventDefault();
            setDialog({ kind: "single", item: focusedItem, action: "request_changes" });
          }
          break;
        case "x":
          if (focusedItem) toggleSelect(focusedItem.id);
          break;
        case "b":
          if (selectedIds.size > 0) {
            // The bulk dialog autofocuses its summary; stop "b" from typing.
            event.preventDefault();
            setDialog({ kind: "bulk" });
          }
          break;
        case "Enter":
          if (focusedItem) {
            event.preventDefault();
            onOpenTask(focusedItem.id);
          }
          break;
        default:
          break;
      }
    };
    window.addEventListener("keydown", onKeyDown);
    return () => window.removeEventListener("keydown", onKeyDown);
  });

  const applySavedFilter = (viewId: string) => {
    const view = savedStore.saved.find((entry) => entry.id === viewId);
    if (!view) {
      setActiveSavedId("");
      return;
    }
    setFiltersState(view.filters);
    setActiveSavedId(view.id);
    persist((store) => ({ ...store, last: view.filters }));
  };

  const saveCurrentFilter = () => {
    const name = (savingName ?? "").trim();
    if (!name) return;
    const entry = {
      id: newSavedReviewFilterId(),
      name,
      filters,
      created_at: new Date().toISOString(),
    };
    persist((store) => ({ ...store, saved: [...store.saved, entry], last: filters }));
    setActiveSavedId(entry.id);
    setSavingName(null);
  };

  const deleteActiveSavedFilter = () => {
    if (!activeSavedId) return;
    persist((store) => ({ ...store, saved: store.saved.filter((entry) => entry.id !== activeSavedId) }));
    setActiveSavedId("");
  };

  const selectedItems = items.filter((item) => selectedIds.has(item.id));

  if (items.length === 0 && queueLoading) {
    return <SkeletonList rows={4} />;
  }

  if (items.length === 0 && queueError) {
    return (
      <ErrorState
        title="Could not load the review queue"
        description={errorMessage(queueError) ?? "The review queue request failed."}
        onRetry={onRetryQueue}
      />
    );
  }

  if (items.length === 0) {
    return (
      <EmptyState
        title="Review queue is clear"
        description="Tasks waiting in a review state on this workspace's boards, and review requests addressed to you, will appear here."
      />
    );
  }

  return (
    <div className="space-y-3">
      <div className="flex flex-wrap items-center gap-2">
        <div className="w-64">
          <Input
            ref={searchRef}
            value={filters.text}
            onChange={(event) => setFilters({ ...filters, text: event.target.value })}
            placeholder="Filter review queue…"
            aria-label="Filter review queue"
          />
        </div>
        <Button
          size="sm"
          variant={filters.requestedFromMe ? "primary" : "outline"}
          aria-pressed={filters.requestedFromMe}
          onClick={() => setFilters({ ...filters, requestedFromMe: !filters.requestedFromMe })}
          title="Only items with a pending review request addressed to me"
        >
          Requested from me ({formatNumber(requestedCount)})
        </Button>
        <div className="w-40">
          <Select
            aria-label="Filter by state"
            value={filters.stateKey}
            onChange={(event) => setFilters({ ...filters, stateKey: event.target.value })}
          >
            <option value="">All states</option>
            {stateOptions.map((value) => (
              <option key={value} value={value}>
                {value}
              </option>
            ))}
          </Select>
        </div>
        <div className="w-40">
          <Select
            aria-label="Filter by priority"
            value={filters.priority}
            onChange={(event) => setFilters({ ...filters, priority: event.target.value })}
          >
            <option value="">All priorities</option>
            {priorityOptions.map((value) => (
              <option key={value} value={value}>
                {value}
              </option>
            ))}
          </Select>
        </div>
        {activeFilterCount > 0 ? (
          <Button size="sm" variant="ghost" onClick={() => setFilters(emptyReviewFilters())}>
            Clear filters
          </Button>
        ) : null}

        <div className="ml-auto flex flex-wrap items-center gap-2">
          <div className="w-48">
            <Select
              aria-label="Apply a saved filter"
              value={activeSavedId}
              onChange={(event) => applySavedFilter(event.target.value)}
            >
              <option value="">Saved filters…</option>
              {savedStore.saved.map((entry) => (
                <option key={entry.id} value={entry.id}>
                  {entry.name}
                </option>
              ))}
            </Select>
          </div>
          <Button size="sm" variant="outline" onClick={() => setSavingName("")}>
            Save filter
          </Button>
          {activeSavedId ? (
            <Button size="sm" variant="ghost" onClick={deleteActiveSavedFilter} aria-label="Delete saved filter">
              Delete
            </Button>
          ) : null}
        </div>
      </div>

      {savingName !== null ? (
        <div className="flex flex-wrap items-center gap-2 rounded-md border border-slate-800 bg-slate-900/60 p-2">
          <div className="w-56">
            <Input
              data-autofocus
              value={savingName}
              onChange={(event) => setSavingName(event.target.value)}
              onKeyDown={(event) => {
                if (event.key === "Enter") saveCurrentFilter();
                if (event.key === "Escape") setSavingName(null);
              }}
              placeholder="Filter name"
              aria-label="Filter name"
            />
          </div>
          <Button size="sm" variant="primary" disabled={!savingName.trim()} onClick={saveCurrentFilter}>
            Save
          </Button>
          <Button size="sm" variant="ghost" onClick={() => setSavingName(null)}>
            Cancel
          </Button>
          <span className="text-[11px] text-slate-500">
            Saved for this identity ({identityId ? identityId.slice(0, 8) : "anonymous"}) in this browser.
          </span>
        </div>
      ) : null}

      {queueError ? (
        <div className="flex items-center gap-2 rounded-md border border-amber-900/60 bg-amber-950/30 px-3 py-2 text-xs text-amber-200">
          <span className="min-w-0 flex-1">
            Could not load review requests addressed to you: {errorMessage(queueError) ?? "request failed"}. Queue items
            still show, but the quick filter may be incomplete.
          </span>
          {onRetryQueue ? (
            <button type="button" onClick={onRetryQueue} className="shrink-0 underline hover:no-underline">
              Retry
            </button>
          ) : null}
        </div>
      ) : queueLoading ? (
        <p className="text-[11px] text-slate-500">Loading review requests addressed to you…</p>
      ) : null}

      {selectedIds.size > 0 ? (
        <div className="sticky top-0 z-10 flex flex-wrap items-center gap-2 rounded-md border border-indigo-700/50 bg-indigo-950/50 px-3 py-2 backdrop-blur">
          <span className="text-xs font-medium text-indigo-200" aria-live="polite">
            {formatNumber(selectedIds.size)} selected
          </span>
          <Button size="sm" variant="primary" onClick={() => setDialog({ kind: "bulk" })}>
            Apply verdict… <Kbd>b</Kbd>
          </Button>
          <Button size="sm" variant="ghost" onClick={() => setSelectedIds(new Set())}>
            Clear <Kbd>Esc</Kbd>
          </Button>
          <span className="ml-auto text-[11px] text-indigo-200/70">
            One shared summary is recorded on each selected task.
          </span>
        </div>
      ) : null}

      <div className="flex flex-wrap items-center gap-x-3 gap-y-1 text-[11px] text-slate-500">
        {filtered.length > 0 ? (
          <label className="flex items-center gap-1.5 text-slate-400">
            <input
              ref={selectAllRef}
              type="checkbox"
              checked={allVisibleSelected}
              onChange={toggleSelectAllVisible}
              aria-label={`Select all ${formatNumber(filtered.length)} visible review items`}
              className="h-3.5 w-3.5 rounded border-slate-600 bg-slate-900 text-indigo-500 focus:ring-indigo-500"
            />
            Select all visible
          </label>
        ) : null}
        {SHORTCUTS.map((shortcut) => (
          <span key={shortcut.keys} className="flex items-center gap-1">
            <Kbd>{shortcut.keys}</Kbd>
            {shortcut.label}
          </span>
        ))}
        <span className="ml-auto">
          {formatNumber(filtered.length)} of {formatNumber(items.length)}
        </span>
      </div>

      {filtered.length === 0 ? (
        <EmptyState
          title="No items match these filters"
          description="Clear the filters or switch off the quick filter to see the rest of the queue."
          action={
            <Button size="sm" variant="outline" onClick={() => setFilters(emptyReviewFilters())}>
              Clear filters
            </Button>
          }
        />
      ) : (
        <Card>
          <div role="list" aria-label="Review queue items" {...listIntent}>
            <VirtualList
              items={filtered}
              getKey={reviewItemKey}
              activeIndex={focusedIndex}
              estimateSize={72}
              className="max-h-[70vh]"
              renderItem={(item, index) => {
                const selected = selectedIds.has(item.id);
                const focused = index === focusedIndex;
                const deepLinked = item.id === deepLinkTaskId;
                return (
                  <div
                    role="listitem"
                    data-prefetch-id={item.id}
                    ref={(node) => {
                      rowRefs.current[index] = node;
                    }}
                    tabIndex={focused ? 0 : -1}
                    aria-setsize={filtered.length}
                    aria-posinset={index + 1}
                    aria-label={`${item.number ? `#${item.number} ` : ""}${item.title}, ${item.stateKey}`}
                    onFocus={() => {
                      setFocusedIndex(index);
                      if (deepLinkTaskId && item.id !== deepLinkTaskId) clearDeepLink();
                    }}
                    className={cn(
                      "flex flex-wrap items-center gap-2 border-b border-slate-800 px-4 py-3 outline-none transition-colors",
                      focused && "bg-slate-800/40 ring-2 ring-inset ring-indigo-500",
                      deepLinked && "border-l-2 border-indigo-400",
                      selected && "bg-indigo-950/30",
                    )}
                  >
                    <label className="flex h-6 w-6 shrink-0 items-center justify-center">
                      <input
                        type="checkbox"
                        checked={selected}
                        onChange={() => toggleSelect(item.id)}
                        aria-label={`Select ${item.number ? `#${item.number} ` : ""}${item.title}`}
                        className="h-3.5 w-3.5 rounded border-slate-600 bg-slate-900 text-indigo-500 focus:ring-indigo-500"
                      />
                    </label>
                    {item.number !== undefined ? (
                      <span className="text-xs text-slate-400">#{item.number}</span>
                    ) : null}
                    <button
                      type="button"
                      onClick={() => onOpenTask(item.id)}
                      className="inline-flex min-h-6 min-w-0 max-w-md items-center truncate text-left text-sm text-slate-100 hover:text-indigo-300"
                      title={item.title}
                    >
                      {item.title}
                    </button>
                    <Badge variant={stateVariant(item.stateKey)}>{item.stateKey}</Badge>
                    {item.typeKey ? <Badge variant="slate">{item.typeKey}</Badge> : null}
                    {item.priority ? (
                      <Badge variant={priorityVariant(item.priority)}>{item.priority}</Badge>
                    ) : null}
                    {item.requestedFromMe ? <Badge variant="amber">requested from me</Badge> : null}
                    {item.boardName ? (
                      <span className="text-[10px] text-slate-500">{item.boardName}</span>
                    ) : null}
                    {item.requestedBy ? (
                      <span className="text-[10px] text-slate-500">by {nameOf(item.requestedBy)}</span>
                    ) : null}
                    {item.requestedAt ? (
                      <span className="text-[10px] text-slate-500" title={formatDateTime(item.requestedAt)}>
                        requested {formatRelative(item.requestedAt)}
                      </span>
                    ) : null}
                    <div className="ml-auto flex flex-wrap items-center gap-2">
                      {item.assigneeIds.length > 0 ? (
                        <div className="flex -space-x-1.5">
                          {item.assigneeIds.slice(0, 3).map((id) => (
                            <span
                              key={id}
                              title={nameOf(id)}
                              className="flex h-6 w-6 items-center justify-center rounded-full border border-slate-700 bg-slate-800 text-[10px] font-semibold text-slate-300"
                            >
                              {initialsOf(nameOf(id))}
                            </span>
                          ))}
                        </div>
                      ) : null}
                      <Button size="sm" variant="outline" onClick={() => onOpenTask(item.id)}>
                        Open
                      </Button>
                      <Button
                        size="sm"
                        variant="primary"
                        onClick={() => setDialog({ kind: "single", item, action: "approve" })}
                      >
                        Approve
                      </Button>
                      <Button
                        size="sm"
                        variant="destructive"
                        onClick={() => setDialog({ kind: "single", item, action: "request_changes" })}
                      >
                        Request changes
                      </Button>
                    </div>
                  </div>
                );
              }}
            />
          </div>
        </Card>
      )}

      {dialog?.kind === "single" ? (
        <ReviewActionDialog
          item={dialog.item}
          action={dialog.action}
          onClose={() => setDialog(null)}
          onDone={() => setDialog(null)}
          onOpenTask={(taskId) => {
            setDialog(null);
            onOpenTask(taskId);
          }}
        />
      ) : null}

      {dialog?.kind === "bulk" ? (
        <BulkVerdictDialog
          items={selectedItems}
          onClose={() => setDialog(null)}
          onSettled={(succeeded, failed) => {
            setSelectedIds((current) => {
              const next = new Set(current);
              for (const id of succeeded) next.delete(id);
              for (const id of failed) next.add(id);
              return next;
            });
          }}
        />
      ) : null}
    </div>
  );
}
