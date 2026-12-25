import { memo, useCallback, useMemo } from "react";
import { Badge } from "@/components/ui/Badge";
import { Button } from "@/components/ui/Button";
import { EmptyState } from "@/components/ui/EmptyState";
import { ErrorState } from "@/components/ui/ErrorState";
import { SkeletonList } from "@/components/ui/Skeleton";
import { VirtualList } from "@/components/ui/VirtualList";
import { formatDateTime, formatRelative, initialsOf } from "@/lib/format";
import { useLocale } from "@/lib/locale";
import type { TaskComment, TaskHistoryEntry, TaskReaction } from "@/lib/api";
import { ReactionBar } from "./ReactionBar";
import { buildTimeline, TimelineEntry } from "./taskDetailHelpers";

export interface TaskActivityProps {
  history: TaskHistoryEntry[];
  comments: TaskComment[];
  isLoading: boolean;
  error?: unknown;
  onRetry: () => void;
  nameOf: (identityId: string) => string;
  hasMore: boolean;
  isLoadingMore: boolean;
  onLoadMore: () => void;
  reactions?: TaskReaction[];
  onToggleReaction?: (targetType: "task" | "comment", targetId: string, emoji: string) => void;
  onRevert?: (entry: TimelineEntry) => void;
}

function errorMessage(error: unknown): string {
  return error instanceof Error ? error.message : "Failed to load activity";
}

function dotClass(entry: TimelineEntry): string {
  if (entry.kind === "comment") return "bg-sky-400/80 ring-sky-950";
  return "bg-indigo-400 ring-indigo-950";
}

export function TaskActivity({
  history,
  comments,
  isLoading,
  error,
  onRetry,
  nameOf,
  hasMore,
  isLoadingMore,
  onLoadMore,
  reactions = [],
  onToggleReaction,
  onRevert,
}: TaskActivityProps) {
  const entries = useMemo(() => buildTimeline(history, comments), [history, comments]);
  const getKey = useCallback((entry: TimelineEntry) => entry.id, []);
  const renderEntry = useCallback(
    (entry: TimelineEntry, index: number) => (
      <TimelineRow
        entry={entry}
        isLast={index === entries.length - 1}
        nameOf={nameOf}
        reactions={reactions}
        onToggleReaction={onToggleReaction}
        onRevert={onRevert}
      />
    ),
    [entries.length, nameOf, reactions, onToggleReaction, onRevert],
  );

  if (isLoading) return <SkeletonList rows={4} />;
  if (error) {
    return <ErrorState title="Could not load activity" description={errorMessage(error)} onRetry={onRetry} />;
  }
  if (entries.length === 0) {
    return <EmptyState title="No activity yet" description="Transitions and comments will show up here." />;
  }

  return (
    <VirtualList
      items={entries}
      getKey={getKey}
      renderItem={renderEntry}
      estimateSize={76}
      className="max-h-[60vh] min-h-24 pr-1"
      hasMore={hasMore}
      onEndReached={onLoadMore}
      footer={
        isLoadingMore ? (
          <p className="py-2 text-center text-xs text-slate-500">Loading older activity…</p>
        ) : hasMore ? (
          <p className="py-2 text-center text-xs text-slate-600">Scroll for older activity</p>
        ) : null
      }
    />
  );
}

interface TimelineRowProps {
  entry: TimelineEntry;
  isLast: boolean;
  nameOf: (identityId: string) => string;
  reactions?: TaskReaction[];
  onToggleReaction?: (targetType: "task" | "comment", targetId: string, emoji: string) => void;
  onRevert?: (entry: TimelineEntry) => void;
}

function TimelineRowInner({ entry, isLast, nameOf, reactions = [], onToggleReaction, onRevert }: TimelineRowProps) {
  useLocale();
  const actor = entry.actorId ? nameOf(entry.actorId) : "system";
  return (
    <div className="relative flex gap-3 pb-4">
      {!isLast ? (
        <span className="absolute left-[5px] top-4 h-full w-px bg-slate-800" aria-hidden="true" />
      ) : null}
      <span className={`relative mt-1.5 h-2.5 w-2.5 shrink-0 rounded-full ring-4 ${dotClass(entry)}`} />
      <div className="min-w-0 flex-1">
        <div className="flex flex-wrap items-center gap-2">
          <span className="text-xs font-medium text-slate-200">{entry.title}</span>
          {entry.badge ? (
            <Badge variant={entry.kind === "comment" ? "blue" : "indigo"}>{entry.badge}</Badge>
          ) : null}
          <span className="ml-auto text-[10px] text-slate-500" title={formatDateTime(entry.at)}>
            {formatRelative(entry.at)}
          </span>
        </div>
        {entry.detail ? (
          <p className="mt-0.5 whitespace-pre-wrap break-words text-xs text-slate-400 [overflow-wrap:anywhere]">{entry.detail}</p>
        ) : null}
        {entry.commentId && onToggleReaction ? (
          <div className="mt-1">
            <ReactionBar
              reactions={reactions}
              targetType="comment"
              targetId={entry.commentId}
              onToggle={onToggleReaction}
            />
          </div>
        ) : null}
        {entry.kind === "transition" && entry.historyId && entry.fromState ? (
          <Button
            size="sm"
            variant="ghost"
            className="mt-1 h-6 px-1.5 text-[10px]"
            onClick={() => onRevert?.(entry)}
          >
            Revert to {entry.fromState}
          </Button>
        ) : null}
        <div className="mt-1 flex items-center gap-1.5 text-[10px] text-slate-500">
          <span className="flex h-4 w-4 items-center justify-center rounded-full bg-slate-800 text-[8px] font-semibold text-slate-300">
            {initialsOf(actor)}
          </span>
          {actor}
        </div>
      </div>
    </div>
  );
}

const sameEntry = (a: TimelineEntry, b: TimelineEntry) =>
  a.id === b.id &&
  a.kind === b.kind &&
  a.at === b.at &&
  a.actorId === b.actorId &&
  a.title === b.title &&
  a.detail === b.detail &&
  a.badge === b.badge;

export const TimelineRow = memo(TimelineRowInner, (prev, next) => {
  return (
    sameEntry(prev.entry, next.entry) &&
    prev.isLast === next.isLast &&
    prev.nameOf === next.nameOf
  );
});
