import { useMemo, useState } from "react";
import { useInfiniteQuery } from "@tanstack/react-query";
import { BoardActivityEntry, BoardDefinition, listBoardActivity } from "@/lib/api";
import { Badge } from "@/components/ui/Badge";
import { Button } from "@/components/ui/Button";
import { Card, CardContent, CardHeader } from "@/components/ui/Card";
import { EmptyState } from "@/components/ui/EmptyState";
import { ErrorState } from "@/components/ui/ErrorState";
import { Input } from "@/components/ui/Input";
import { Select } from "@/components/ui/Select";
import { SkeletonList } from "@/components/ui/Skeleton";
import { cn } from "@/components/ui/cn";
import { formatDateTime, formatNumber, formatRelative, initialsOf } from "@/lib/format";
import {
  ACTIVITY_KIND_OPTIONS,
  ACTIVITY_PAGE_SIZE,
  ActivityFilters,
  activityActorLabel,
  activityDetail,
  activityDotClass,
  activityKindLabel,
  activityKindVariant,
  emptyActivityFilters,
  filterActivity,
  hasActiveActivityFilters,
  nextActivityOffset,
} from "./presenceActivity";

export interface BoardActivityFeedProps {
  boards: BoardDefinition[];
  boardsLoading: boolean;
  boardId: string;
  onBoardChange: (boardId: string) => void;
  onOpenTask: (taskId: string) => void;
  /** Optional controlled filters; the page backs them with the URL. */
  filters?: ActivityFilters;
  onFiltersChange?: (filters: ActivityFilters) => void;
}

/**
 * Chronological board feed (newest first) merging transitions, comments,
 * presence heartbeats and task events. Server pages are loaded with offset
 * pagination; the kind/actor/task filters narrow the entries loaded so far.
 */
export function BoardActivityFeed({
  boards,
  boardsLoading,
  boardId,
  onBoardChange,
  onOpenTask,
  filters: controlledFilters,
  onFiltersChange,
}: BoardActivityFeedProps) {
  const [localFilters, setLocalFilters] = useState<ActivityFilters>(emptyActivityFilters);
  const filters = controlledFilters ?? localFilters;
  const setFilters = onFiltersChange ?? setLocalFilters;

  const feedQuery = useInfiniteQuery({
    queryKey: ["board-activity", boardId],
    queryFn: ({ pageParam }) =>
      listBoardActivity(boardId, { limit: ACTIVITY_PAGE_SIZE, offset: pageParam }),
    initialPageParam: 0,
    getNextPageParam: (lastPage, allPages) =>
      nextActivityOffset(
        allPages.reduce((sum, page) => sum + page.length, 0),
        lastPage.total,
      ),
    enabled: boardId !== "",
  });

  const pages = feedQuery.data?.pages ?? [];
  const entries = useMemo(() => pages.flatMap((page) => Array.from(page)), [pages]);
  const total = pages.length > 0 ? pages[pages.length - 1].total : 0;
  const filtered = useMemo(() => filterActivity(entries, filters), [entries, filters]);
  const filtersActive = hasActiveActivityFilters(filters);

  const updateFilter = <K extends keyof ActivityFilters>(key: K, value: ActivityFilters[K]) =>
    setFilters({ ...filters, [key]: value });

  return (
    <Card className="flex min-w-0 flex-col">
      <CardHeader className="flex flex-wrap items-center gap-2">
        <h2 className="text-[13px] font-semibold leading-5 tracking-tight text-slate-100">Board activity</h2>
        {feedQuery.data ? (
          <Badge variant="slate" title="Entries on the board, all pages">
            {formatNumber(total)} total
          </Badge>
        ) : null}
        <div className="ml-auto flex flex-wrap items-center gap-2">
          <label className="flex items-center gap-1.5 text-[10px] uppercase tracking-label text-slate-500">
            Board
            <Select
              aria-label="Board"
              className="w-48"
              value={boardId}
              onChange={(event) => onBoardChange(event.target.value)}
              disabled={boardsLoading || boards.length === 0}
            >
              {boards.length === 0 ? <option value="">{boardsLoading ? "Loading boards…" : "No boards"}</option> : null}
              {boards.map((board) => (
                <option key={board.id} value={board.id}>
                  {board.name}
                </option>
              ))}
            </Select>
          </label>
          <Button
            size="sm"
            variant="ghost"
            onClick={() => void feedQuery.refetch()}
            disabled={feedQuery.isFetching || boardId === ""}
          >
            Refresh
          </Button>
        </div>
      </CardHeader>

      <div className="flex flex-wrap items-end gap-2 border-b border-slate-800 px-4 py-2">
        <label className="flex flex-col gap-1 text-[10px] uppercase tracking-label text-slate-500">
          Search
          <Input
            aria-label="Search activity"
            className="w-56"
            placeholder="Summary, action, actor…"
            value={filters.text}
            onChange={(event) => updateFilter("text", event.target.value)}
          />
        </label>
        <label className="flex flex-col gap-1 text-[10px] uppercase tracking-label text-slate-500">
          Kind
          <Select
            aria-label="Activity kind"
            className="w-40"
            value={filters.kind}
            onChange={(event) => updateFilter("kind", event.target.value as ActivityFilters["kind"])}
          >
            {ACTIVITY_KIND_OPTIONS.map((option) => (
              <option key={option.value} value={option.value}>
                {option.label}
              </option>
            ))}
          </Select>
        </label>
        <label className="flex flex-col gap-1 text-[10px] uppercase tracking-label text-slate-500">
          Actor
          <Input
            aria-label="Filter by actor"
            className="w-40"
            placeholder="Name or id"
            value={filters.actor}
            onChange={(event) => updateFilter("actor", event.target.value)}
          />
        </label>
        <label className="flex flex-col gap-1 text-[10px] uppercase tracking-label text-slate-500">
          Task
          <Input
            aria-label="Filter by task"
            className="w-44"
            placeholder="Title or id"
            value={filters.task}
            onChange={(event) => updateFilter("task", event.target.value)}
          />
        </label>
        {filtersActive ? (
          <Button size="sm" variant="outline" onClick={() => setFilters(emptyActivityFilters)}>
            Clear filters
          </Button>
        ) : null}
      </div>

      <CardContent className="min-w-0 flex-1">
        {boardId === "" ? (
          <EmptyState
            title={boardsLoading ? "Loading boards…" : "No board to show"}
            description={
              boardsLoading
                ? undefined
                : "Create a board in this workspace to see its activity feed."
            }
          />
        ) : feedQuery.isLoading ? (
          <SkeletonList rows={5} />
        ) : feedQuery.error ? (
          <ErrorState
            title="Could not load board activity"
            description={feedQuery.error instanceof Error ? feedQuery.error.message : undefined}
            onRetry={() => void feedQuery.refetch()}
          />
        ) : total === 0 ? (
          <EmptyState
            title="No activity yet"
            description="Transitions, comments, task events and agent presence heartbeats on this board will show up here."
          />
        ) : filtered.length === 0 ? (
          <EmptyState
            title={filters.text.trim() ? "No entries match this search" : "No entries match these filters"}
            description={`${formatNumber(entries.length)} loaded of ${formatNumber(total)} entries, none matching. Clear the filters or load older entries.`}
            action={
              <div className="flex flex-wrap items-center justify-center gap-2">
                <Button size="sm" variant="outline" onClick={() => setFilters(emptyActivityFilters)}>
                  Clear filters
                </Button>
                {feedQuery.hasNextPage ? (
                  <Button
                    size="sm"
                    variant="ghost"
                    onClick={() => void feedQuery.fetchNextPage()}
                    disabled={feedQuery.isFetchingNextPage}
                  >
                    {feedQuery.isFetchingNextPage ? "Loading…" : "Load older"}
                  </Button>
                ) : null}
              </div>
            }
          />
        ) : (
          <ol className="min-w-0" aria-label="Board activity feed">
            {filtered.map((entry, index) => (
              <ActivityRow
                key={entry.id}
                entry={entry}
                isLast={index === filtered.length - 1}
                onOpenTask={onOpenTask}
              />
            ))}
          </ol>
        )}
      </CardContent>

      <div className="flex flex-wrap items-center gap-2 border-t border-slate-800 px-4 py-2">
        <p role="status" aria-live="polite" className="text-[10px] text-slate-500">
          Showing {formatNumber(filtered.length)} of {formatNumber(entries.length)} loaded · {formatNumber(total)} total
          {filtersActive ? " · filters apply to loaded entries" : ""}
        </p>
        <div className="ml-auto flex flex-wrap items-center gap-2">
          {feedQuery.hasNextPage ? (
            <Button
              size="sm"
              variant="outline"
              onClick={() => void feedQuery.fetchNextPage()}
              disabled={feedQuery.isFetchingNextPage}
            >
              {feedQuery.isFetchingNextPage ? "Loading…" : "Load older"}
            </Button>
          ) : entries.length > 0 ? (
            <span className="text-[10px] text-slate-500">End of feed</span>
          ) : null}
        </div>
      </div>
    </Card>
  );
}

interface ActivityRowProps {
  entry: BoardActivityEntry;
  isLast: boolean;
  onOpenTask: (taskId: string) => void;
}

function ActivityRow({ entry, isLast, onOpenTask }: ActivityRowProps) {
  const actor = activityActorLabel(entry);
  const detail = activityDetail(entry);
  const summary = entry.summary?.trim() || entry.action;

  return (
    <li className="relative flex gap-3 pb-4">
      {!isLast ? (
        <span aria-hidden="true" className="absolute left-[5px] top-4 h-full w-px bg-slate-800" />
      ) : null}
      <span
        aria-hidden="true"
        className={cn("relative mt-1.5 h-2.5 w-2.5 shrink-0 rounded-full ring-4", activityDotClass(entry.kind))}
      />
      <div className="min-w-0 flex-1">
        <div className="flex flex-wrap items-center gap-2">
          <Badge variant={activityKindVariant(entry.kind)}>{activityKindLabel(entry.kind)}</Badge>
          {entry.task_id ? (
            <button
              type="button"
              onClick={() => onOpenTask(entry.task_id as string)}
              className="min-w-0 max-w-full truncate text-xs font-medium text-slate-200 underline-offset-2 hover:underline"
              aria-label={`Open task ${entry.task_title || entry.task_id}`}
            >
              {entry.task_title || entry.task_id}
            </button>
          ) : null}
          <time
            dateTime={entry.occurred_at}
            title={formatDateTime(entry.occurred_at)}
            className="ml-auto text-[10px] text-slate-500"
          >
            {formatRelative(entry.occurred_at)}
          </time>
        </div>
        <p className="mt-0.5 whitespace-pre-wrap break-words text-xs text-slate-300">{summary}</p>
        {detail ? (
          <p className="mt-0.5 whitespace-pre-wrap break-words border-l border-slate-800 pl-2 text-[11px] italic text-slate-400">
            {detail}
          </p>
        ) : null}
        <div className="mt-1 flex flex-wrap items-center gap-1.5 text-[10px] text-slate-500">
          <span
            aria-hidden="true"
            className="flex h-4 w-4 items-center justify-center rounded-full bg-slate-800 text-[8px] font-semibold text-slate-300"
          >
            {initialsOf(actor)}
          </span>
          <span>{actor}</span>
          <span aria-hidden="true">·</span>
          <span className="font-mono">{entry.action}</span>
        </div>
      </div>
    </li>
  );
}
