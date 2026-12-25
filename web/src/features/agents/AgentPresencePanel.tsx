import { useMemo, useState } from "react";
import { useQueries, useQuery } from "@tanstack/react-query";
import { AgentPresence, getTask, listAgentPresence, Task } from "@/lib/api";
import { Badge, stateVariant } from "@/components/ui/Badge";
import { Button } from "@/components/ui/Button";
import { Card, CardContent, CardHeader } from "@/components/ui/Card";
import { EmptyState } from "@/components/ui/EmptyState";
import { ErrorState } from "@/components/ui/ErrorState";
import { Select } from "@/components/ui/Select";
import { SkeletonList } from "@/components/ui/Skeleton";
import { cn } from "@/components/ui/cn";
import { formatDateTime, formatNumber, formatRelative, shortId } from "@/lib/format";
import {
  DEFAULT_PRESENCE_WINDOW,
  PRESENCE_STATUSES,
  PRESENCE_WINDOWS,
  presenceDotClass,
  presenceName,
  presenceStatusLabel,
  presenceTone,
} from "./presenceActivity";

export interface AgentPresencePanelProps {
  onOpenTask: (taskId: string) => void;
}

const MAX_RESOLVED_TASKS = 40;

/**
 * Live agent presence: who heartbeat recently, their status, when they were
 * last seen and the tasks they reported. Polls every 30 seconds and is also
 * refreshed by the page's live event subscription.
 */
export function AgentPresencePanel({ onOpenTask }: AgentPresencePanelProps) {
  const [windowSeconds, setWindowSeconds] = useState<number>(DEFAULT_PRESENCE_WINDOW);
  const [status, setStatus] = useState("");

  const presenceQuery = useQuery({
    queryKey: ["agent-presence", windowSeconds, status],
    queryFn: () =>
      listAgentPresence({
        active_within_seconds: windowSeconds,
        status: status || undefined,
        limit: 100,
      }),
    refetchInterval: 30_000,
  });

  const presence = useMemo(() => Array.from(presenceQuery.data ?? []), [presenceQuery.data]);
  const taskIds = useMemo(() => {
    const seen = new Set<string>();
    for (const row of presence) {
      for (const id of row.task_ids ?? []) {
        if (id) seen.add(id);
        if (seen.size >= MAX_RESOLVED_TASKS) return Array.from(seen);
      }
    }
    return Array.from(seen);
  }, [presence]);

  const taskQueries = useQueries({
    queries: taskIds.map((id) => ({
      queryKey: ["task", id],
      queryFn: () => getTask(id),
      staleTime: 60_000,
      retry: false,
    })),
  });
  const taskById = useMemo(() => {
    const map = new Map<string, Task>();
    taskQueries.forEach((query) => {
      if (query.data) map.set(query.data.id, query.data);
    });
    return map;
  }, [taskQueries]);

  const windowLabel = PRESENCE_WINDOWS.find((option) => option.value === windowSeconds)?.label ?? "window";
  const total = presenceQuery.data?.total ?? presence.length;

  return (
    <Card className="flex min-w-0 flex-col">
      <CardHeader className="flex flex-wrap items-center gap-2">
        <h2 className="text-[13px] font-semibold leading-5 tracking-tight text-slate-100">Live presence</h2>
        <Badge variant="green" title={`${formatNumber(total)} agent${total === 1 ? "" : "s"} seen in the last ${windowLabel}`}>
          {formatNumber(total)} seen
        </Badge>
        <Button
          className="ml-auto"
          size="sm"
          variant="ghost"
          onClick={() => void presenceQuery.refetch()}
          disabled={presenceQuery.isFetching}
        >
          Refresh
        </Button>
      </CardHeader>

      <div className="flex flex-wrap items-end gap-2 border-b border-slate-800 px-4 py-2">
        <label className="flex flex-col gap-1 text-[10px] uppercase tracking-label text-slate-500">
          Seen within
          <Select
            aria-label="Presence window"
            className="w-36"
            value={String(windowSeconds)}
            onChange={(event) => setWindowSeconds(Number(event.target.value))}
          >
            {PRESENCE_WINDOWS.map((option) => (
              <option key={option.value} value={option.value}>
                {option.label}
              </option>
            ))}
          </Select>
        </label>
        <label className="flex flex-col gap-1 text-[10px] uppercase tracking-label text-slate-500">
          Status
          <Select
            aria-label="Agent status"
            className="w-36"
            value={status}
            onChange={(event) => setStatus(event.target.value)}
          >
            <option value="">Any status</option>
            {PRESENCE_STATUSES.map((option) => (
              <option key={option} value={option}>
                {option}
              </option>
            ))}
          </Select>
        </label>
      </div>

      <CardContent className="min-w-0 flex-1">
        {presenceQuery.isLoading ? (
          <SkeletonList rows={3} />
        ) : presenceQuery.error ? (
          <ErrorState
            title="Could not load agent presence"
            description={presenceQuery.error instanceof Error ? presenceQuery.error.message : undefined}
            onRetry={() => void presenceQuery.refetch()}
          />
        ) : presence.length === 0 ? (
          <EmptyState
            title={`No agents seen in the last ${windowLabel}`}
            description={
              status
                ? `No ${status} agents heartbeat in that window. Widen the window or clear the status filter.`
                : "Agents appear here after they send a presence heartbeat (POST /agent/presence)."
            }
          />
        ) : (
          <ul className="space-y-2" aria-label="Agent presence">
            {presence.map((row) => (
              <PresenceRow key={row.agent_id} presence={row} taskById={taskById} onOpenTask={onOpenTask} />
            ))}
          </ul>
        )}
      </CardContent>

      <p className="border-t border-slate-800 px-4 py-2 text-[10px] text-slate-500">
        Tenant-wide · refreshes every 30 s · last heartbeat wins
        {total > presence.length ? ` · showing ${formatNumber(presence.length)} of ${formatNumber(total)}` : ""}
      </p>
    </Card>
  );
}

interface PresenceRowProps {
  presence: AgentPresence;
  taskById: Map<string, Task>;
  onOpenTask: (taskId: string) => void;
}

function PresenceRow({ presence, taskById, onOpenTask }: PresenceRowProps) {
  const tone = presenceTone(presence.status);
  const status = presenceStatusLabel(presence.status);
  const name = presenceName(presence);

  return (
    <li className="rounded border border-slate-800 bg-slate-950/40 p-3">
      <div className="flex flex-wrap items-start gap-2">
        <span
          aria-hidden="true"
          className={cn("mt-1.5 h-2 w-2 shrink-0 rounded-full", presenceDotClass[tone])}
        />
        <div className="min-w-0 flex-1">
          <p className="truncate text-sm font-medium text-slate-100">{name}</p>
          <p className="mt-0.5 text-[11px] text-slate-400">
            <span className="uppercase tracking-wide">{status}</span>
            <span aria-hidden="true"> · </span>
            last seen{" "}
            <time dateTime={presence.last_seen_at} title={formatDateTime(presence.last_seen_at)}>
              {formatRelative(presence.last_seen_at)}
            </time>
          </p>
        </div>
        <Badge variant={presence.active_task_count > 0 ? "amber" : "slate"}>
          {formatNumber(presence.active_task_count)} active
        </Badge>
      </div>

      {(presence.task_ids ?? []).length > 0 ? (
        <ul className="mt-2 flex flex-wrap gap-1" aria-label={`Tasks reported by ${name}`}>
          {(presence.task_ids ?? []).map((taskId) => {
            const task = taskById.get(taskId);
            return (
              <li key={taskId}>
                <button
                  type="button"
                  onClick={() => onOpenTask(taskId)}
                  aria-label={`Open task ${task ? `#${task.number} ${task.title}` : shortId(taskId)}`}
                  className="flex max-w-[16rem] items-center gap-1.5 rounded border border-slate-800 bg-slate-900 px-1.5 py-0.5 text-left text-[11px] text-slate-300 hover:border-slate-600 hover:text-slate-100"
                >
                  <span className="shrink-0 font-mono text-[10px] text-slate-500">
                    #{task?.number ?? shortId(taskId)}
                  </span>
                  <span className="truncate">{task?.title ?? "Task"}</span>
                  {task?.state_key ? (
                    <Badge variant={stateVariant(task.state_key)}>{task.state_key}</Badge>
                  ) : null}
                </button>
              </li>
            );
          })}
        </ul>
      ) : (
        <p className="mt-1.5 pl-4 text-[11px] text-slate-500">No active tasks reported.</p>
      )}
    </li>
  );
}
