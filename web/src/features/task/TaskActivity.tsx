import { Badge } from "@/components/ui/Badge";
import { EmptyState } from "@/components/ui/EmptyState";
import { ErrorState } from "@/components/ui/ErrorState";
import { SkeletonList } from "@/components/ui/Skeleton";
import { formatDateTime, formatRelative, initialsOf } from "@/lib/format";
import type { TaskComment, TaskHistoryEntry } from "@/lib/api";
import { buildTimeline, TimelineEntry } from "./taskDetailHelpers";

export interface TaskActivityProps {
  history: TaskHistoryEntry[];
  comments: TaskComment[];
  isLoading: boolean;
  error?: unknown;
  onRetry: () => void;
  nameOf: (identityId: string) => string;
}

function errorMessage(error: unknown): string {
  return error instanceof Error ? error.message : "Failed to load activity";
}

function dotClass(entry: TimelineEntry): string {
  if (entry.kind === "comment") return "bg-sky-400/80 ring-sky-950";
  return "bg-indigo-400 ring-indigo-950";
}

export function TaskActivity({ history, comments, isLoading, error, onRetry, nameOf }: TaskActivityProps) {
  if (isLoading) return <SkeletonList rows={4} />;
  if (error) {
    return <ErrorState title="Could not load activity" description={errorMessage(error)} onRetry={onRetry} />;
  }
  const entries = buildTimeline(history, comments);
  if (entries.length === 0) {
    return <EmptyState title="No activity yet" description="Transitions and comments will show up here." />;
  }

  return (
    <ol className="space-y-0">
      {entries.map((entry, index) => {
        const actor = entry.actorId ? nameOf(entry.actorId) : "system";
        return (
          <li key={entry.id} className="relative flex gap-3 pb-4">
            {index < entries.length - 1 ? (
              <span className="absolute left-[5px] top-4 h-full w-px bg-slate-800" aria-hidden="true" />
            ) : null}
            <span className={`relative mt-1.5 h-2.5 w-2.5 shrink-0 rounded-full ring-4 ${dotClass(entry)}`} />
            <div className="min-w-0 flex-1">
              <div className="flex flex-wrap items-center gap-2">
                <span className="text-xs font-medium text-slate-200">{entry.title}</span>
                {entry.badge ? <Badge variant={entry.kind === "comment" ? "blue" : "indigo"}>{entry.badge}</Badge> : null}
                <span className="ml-auto text-[10px] text-slate-500" title={formatDateTime(entry.at)}>
                  {formatRelative(entry.at)}
                </span>
              </div>
              {entry.detail ? (
                <p className="mt-0.5 whitespace-pre-wrap text-xs text-slate-400">{entry.detail}</p>
              ) : null}
              <div className="mt-1 flex items-center gap-1.5 text-[10px] text-slate-500">
                <span className="flex h-4 w-4 items-center justify-center rounded-full bg-slate-800 text-[8px] font-semibold text-slate-300">
                  {initialsOf(actor)}
                </span>
                {actor}
              </div>
            </div>
          </li>
        );
      })}
    </ol>
  );
}
