import { useMemo, useState } from "react";
import { useInfiniteQuery } from "@tanstack/react-query";
import { Badge } from "@/components/ui/Badge";
import { Button } from "@/components/ui/Button";
import { EmptyState } from "@/components/ui/EmptyState";
import { ErrorState } from "@/components/ui/ErrorState";
import { SkeletonList } from "@/components/ui/Skeleton";
import { formatDateTime, formatRelative } from "@/lib/format";
import {
  listTaskTimeline,
  type TaskTimelineEntry,
  type TaskTimelineKind,
} from "@/lib/api";

const PAGE_SIZE = 30;
const KINDS: Array<{ key: TaskTimelineKind; label: string; variant: "slate" | "indigo" | "blue" | "green" | "amber" | "purple" | "red" }> = [
  { key: "state", label: "State", variant: "indigo" },
  { key: "assignee", label: "Assignee", variant: "blue" },
  { key: "comment", label: "Comments", variant: "slate" },
  { key: "link", label: "Links", variant: "purple" },
  { key: "attachment", label: "Attachments", variant: "green" },
  { key: "review", label: "Reviews", variant: "amber" },
  { key: "automation", label: "Automation", variant: "red" },
];

export interface TaskTimelineProps {
  taskId: string;
  enabled: boolean;
  nameOf: (identityId: string) => string;
}

function entryDot(kind: TaskTimelineKind): string {
  switch (kind) {
    case "state": return "bg-indigo-400 ring-indigo-950";
    case "assignee": return "bg-sky-400 ring-sky-950";
    case "comment": return "bg-slate-400 ring-slate-900";
    case "link": return "bg-violet-400 ring-violet-950";
    case "attachment": return "bg-emerald-400 ring-emerald-950";
    case "review": return "bg-amber-400 ring-amber-950";
    default: return "bg-rose-400 ring-rose-950";
  }
}

function kindMeta(kind: TaskTimelineKind) {
  return KINDS.find((entry) => entry.key === kind) ?? { key: kind, label: kind, variant: "slate" as const };
}

export function TaskTimeline({ taskId, enabled, nameOf }: TaskTimelineProps) {
  const [kinds, setKinds] = useState<TaskTimelineKind[]>([]);
  const query = useInfiniteQuery({
    queryKey: ["task-timeline", taskId, kinds],
    enabled,
    initialPageParam: 0,
    queryFn: ({ pageParam }) =>
      listTaskTimeline(taskId, {
        kind: kinds.length > 0 ? kinds : undefined,
        limit: PAGE_SIZE,
        offset: pageParam,
      }),
    getNextPageParam: (lastPage, pages) => {
      const loaded = pages.reduce((sum, page) => sum + page.items.length, 0);
      return loaded < lastPage.total ? loaded : undefined;
    },
  });

  const entries = useMemo(
    () => query.data?.pages.flatMap((page) => page.items) ?? [],
    [query.data?.pages],
  );
  const toggle = (kind: TaskTimelineKind) =>
    setKinds((current) =>
      current.includes(kind) ? current.filter((entry) => entry !== kind) : [...current, kind],
    );

  return (
    <div className="space-y-3">
      <div role="group" aria-label="Timeline filters" className="flex flex-wrap gap-1.5">
        <Button
          size="sm"
          variant={kinds.length === 0 ? "secondary" : "ghost"}
          aria-pressed={kinds.length === 0}
          onClick={() => setKinds([])}
        >
          All
        </Button>
        {KINDS.map((entry) => {
          const active = kinds.includes(entry.key);
          return (
            <Button
              key={entry.key}
              size="sm"
              variant={active ? "secondary" : "ghost"}
              aria-pressed={active}
              onClick={() => toggle(entry.key)}
            >
              {entry.label}
            </Button>
          );
        })}
      </div>

      {query.isLoading ? (
        <SkeletonList rows={4} />
      ) : query.isError ? (
        <ErrorState
          title="Could not load the timeline"
          description={query.error instanceof Error ? query.error.message : undefined}
          onRetry={() => void query.refetch()}
        />
      ) : entries.length === 0 ? (
        <EmptyState
          title="Nothing on this timeline yet"
          description="State changes, assignees, comments, links, attachments, reviews and automation events appear here."
        />
      ) : (
        <ol className="space-y-0">
          {entries.map((entry: TaskTimelineEntry, index) => {
            const meta = kindMeta(entry.kind);
            const rule = typeof entry.meta?.rule_name === "string" ? entry.meta.rule_name : "";
            return (
              <li key={`${entry.kind}-${entry.id}`} className="relative flex gap-3 pb-4">
                {index !== entries.length - 1 ? (
                  <span className="absolute left-[5px] top-4 h-full w-px bg-slate-800" aria-hidden="true" />
                ) : null}
                <span className={`relative mt-1.5 h-2.5 w-2.5 shrink-0 rounded-full ring-4 ${entryDot(entry.kind)}`} />
                <div className="min-w-0 flex-1">
                  <div className="flex flex-wrap items-center gap-2">
                    <span className="text-xs font-medium text-slate-200">{entry.title}</span>
                    <Badge variant={meta.variant}>{meta.label}</Badge>
                    <span className="ml-auto text-[10px] text-slate-500" title={formatDateTime(entry.at)}>
                      {formatRelative(entry.at)}
                    </span>
                  </div>
                  {entry.meta?.hidden ? <p className="mt-0.5 text-xs italic text-slate-400">Hidden card</p> : null}
                  {entry.detail ? (
                    <p className="mt-0.5 whitespace-pre-wrap break-words text-xs text-slate-400 [overflow-wrap:anywhere]">
                      {entry.detail}
                    </p>
                  ) : null}
                  <p className="mt-1 text-[10px] text-slate-500">
                    {rule || (entry.actor_id ? nameOf(entry.actor_id) : "system")}
                    {rule ? " · automation" : entry.actor_type ? ` · ${entry.actor_type}` : ""}
                  </p>
                </div>
              </li>
            );
          })}
        </ol>
      )}

      {query.hasNextPage ? (
        <div className="text-center">
          <Button
            size="sm"
            variant="outline"
            disabled={query.isFetchingNextPage}
            onClick={() => void query.fetchNextPage()}
          >
            {query.isFetchingNextPage ? "Loading…" : "Load older events"}
          </Button>
        </div>
      ) : null}
    </div>
  );
}
