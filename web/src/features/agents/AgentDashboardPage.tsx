import { useEffect, useMemo, useState } from "react";
import { useLocation, useParams } from "react-router-dom";
import { useQueries, useQuery, useQueryClient } from "@tanstack/react-query";
import {
  AgentExecution,
  AgentProfile,
  getBoardSnapshot,
  getTask,
  getSessionIdentity,
  Identity,
  listAgentCapabilities,
  listAgentExecutions,
  listAgents,
  listBoards,
  listIdentities,
  listReviewQueue,
  listTasks,
  Task,
} from "@/lib/api";
import { Badge, stateVariant } from "@/components/ui/Badge";
import { getPrefetchBudget } from "@/lib/prefetchBudget";
import { useListPrefetch } from "@/lib/useListPrefetch";
import { Button } from "@/components/ui/Button";
import { Card } from "@/components/ui/Card";
import { EmptyState } from "@/components/ui/EmptyState";
import { ErrorState } from "@/components/ui/ErrorState";
import { SkeletonList } from "@/components/ui/Skeleton";
import { Tabs } from "@/components/ui/Tabs";
import { cn } from "@/components/ui/cn";
import TaskDrawer from "@/features/task/TaskDrawer";
import { formatNumber, initialsOf, shortId } from "@/lib/format";
import { buildReviewItems } from "./reviewHelpers";
import { ReviewQueue } from "./ReviewQueue";

// ------------------------------------------------------------------ helpers

function isActiveExecution(execution: AgentExecution): boolean {
  if (execution.finished_at) return false;
  const status = execution.status.toLowerCase();
  return !["completed", "failed", "cancelled", "canceled", "timeout", "terminated"].includes(status);
}

function uniqueBy<T>(items: T[], key: (item: T) => string): T[] {
  const seen = new Set<string>();
  const out: T[] = [];
  for (const item of items) {
    const value = key(item);
    if (seen.has(value)) continue;
    seen.add(value);
    out.push(item);
  }
  return out;
}

type PresenceTone = "green" | "amber" | "red" | "slate";

function presenceOf(profile: AgentProfile | undefined, running: number): { label: string; tone: PresenceTone } {
  const status = (profile?.status ?? "").toLowerCase();
  if (["disabled", "offline", "archived", "inactive"].includes(status)) return { label: "offline", tone: "red" };
  if (["paused", "suspended"].includes(status)) return { label: "paused", tone: "amber" };
  if (running > 0) return { label: "working", tone: "green" };
  if (status && !["active", "available", "idle"].includes(status)) return { label: status, tone: "slate" };
  return { label: "available", tone: "green" };
}

const presenceDot: Record<PresenceTone, string> = {
  green: "bg-emerald-400",
  amber: "bg-amber-400",
  red: "bg-red-400",
  slate: "bg-slate-500",
};

interface AgentRow {
  identity: Identity;
  profile?: AgentProfile;
  running: AgentExecution[];
  currentTasks: Task[];
  assignedCount: number;
}

// ------------------------------------------------------------------ page

export default function AgentDashboardPage() {
  const params = useParams();
  const location = useLocation();
  const workspaceId = params.workspaceId ?? "";
  const reviewPath = location.pathname.endsWith("review-queue");
  const [tab, setTab] = useState(reviewPath ? "review" : "agents");
  const [drawerTaskId, setDrawerTaskId] = useState<string | null>(null);
  const identityId = getSessionIdentity()?.id ?? "";

  useEffect(() => {
    setTab(reviewPath ? "review" : "agents");
  }, [reviewPath]);

  const identitiesQuery = useQuery({
    queryKey: ["identities"],
    queryFn: () => listIdentities({ limit: 500 }),
  });
  const agentsQuery = useQuery({ queryKey: ["agents"], queryFn: listAgents });
  const capabilitiesQuery = useQuery({
    queryKey: ["agent-capabilities"],
    queryFn: listAgentCapabilities,
  });
  const executionsQuery = useQuery({
    queryKey: ["agent-executions", "dashboard"],
    queryFn: () => listAgentExecutions({}),
  });
  const tasksQuery = useQuery({
    queryKey: ["tasks", "agent-dashboard", workspaceId],
    queryFn: () => listTasks({ workspace_id: workspaceId, limit: 200 }),
    enabled: workspaceId !== "",
  });
  const boardsQuery = useQuery({
    queryKey: ["boards", workspaceId],
    queryFn: () => listBoards(workspaceId),
    enabled: workspaceId !== "",
  });
  const snapshotQueries = useQueries({
    queries: (boardsQuery.data ?? []).slice(0, 12).map((board) => ({
      queryKey: ["board-snapshot", board.id],
      queryFn: () => getBoardSnapshot(board.id),
    })),
  });
  const reviewQueueQuery = useQuery({
    queryKey: ["review-queue", identityId],
    queryFn: () => listReviewQueue(200),
    enabled: identityId !== "" && tab === "review",
  });

  const nameById = useMemo(() => {
    const map = new Map<string, string>();
    for (const identity of identitiesQuery.data ?? []) {
      map.set(identity.id, identity.display_name || identity.username || identity.id);
    }
    return map;
  }, [identitiesQuery.data]);
  const nameOf = (id: string) => nameById.get(id) ?? id;

  const capabilityByKey = useMemo(() => {
    const map = new Map<string, { name: string; description?: string }>();
    for (const capability of capabilitiesQuery.data ?? []) {
      map.set(capability.key, { name: capability.name, description: capability.description });
    }
    return map;
  }, [capabilitiesQuery.data]);

  const taskById = useMemo(() => {
    const map = new Map<string, Task>();
    for (const task of tasksQuery.data ?? []) map.set(task.id, task);
    return map;
  }, [tasksQuery.data]);

  const queryClient = useQueryClient();
  const listIntent = useListPrefetch((taskId) => {
    void getPrefetchBudget(queryClient).prefetch({
      queryKey: ["task", taskId],
      queryFn: ({ signal }) => getTask(taskId, signal),
    });
  });

  const agentRows = useMemo<AgentRow[]>(() => {
    const agentIdentities = Array.from(identitiesQuery.data ?? []).filter((identity) => identity.type === "agent");
    const executions = Array.from(executionsQuery.data ?? []);
    const tasks = Array.from(tasksQuery.data ?? []);
    return agentIdentities.map((identity) => {
      const profile = (agentsQuery.data ?? []).find((item) => item.id === identity.id);
      const running = executions.filter((execution) => execution.agent_id === identity.id && isActiveExecution(execution));
      const fromExecutions = running.map((execution) => taskById.get(execution.task_id)).filter((task): task is Task => !!task);
      const assigned = tasks.filter((task) => (task.assignee_ids ?? []).includes(identity.id));
      const currentTasks = uniqueBy([...fromExecutions, ...assigned], (task) => task.id).slice(0, 5);
      return { identity, profile, running, currentTasks, assignedCount: assigned.length };
    });
  }, [identitiesQuery.data, executionsQuery.data, tasksQuery.data, agentsQuery.data, taskById]);

  const activeAgentCount = agentRows.filter((row) => row.running.length > 0 || row.currentTasks.length > 0).length;

  const snapshotData = snapshotQueries.map((query) => query.data);
  const boardNameById = useMemo(() => {
    const map = new Map<string, string>();
    for (const board of boardsQuery.data ?? []) map.set(board.id, board.name);
    return map;
  }, [boardsQuery.data]);
  const reviewItems = useMemo(
    () =>
      buildReviewItems(
        snapshotData,
        Array.from(tasksQuery.data ?? []),
        Array.from(reviewQueueQuery.data ?? []),
        boardNameById,
      ),
    // snapshotData is rebuilt from the snapshot queries on each render.
    [snapshotData, tasksQuery.data, reviewQueueQuery.data, boardNameById],
  );

  const reviewLoading = boardsQuery.isLoading || snapshotQueries.some((query) => query.isLoading) || tasksQuery.isLoading;
  const reviewError =
    boardsQuery.error ??
    snapshotQueries.find((query) => query.error)?.error ??
    tasksQuery.error;

  const agentsLoading = identitiesQuery.isLoading || agentsQuery.isLoading;
  const agentsError = identitiesQuery.error ?? agentsQuery.error;

  const reload = () => {
    void identitiesQuery.refetch();
    void agentsQuery.refetch();
    void executionsQuery.refetch();
    void tasksQuery.refetch();
    void boardsQuery.refetch();
    void reviewQueueQuery.refetch();
    for (const query of snapshotQueries) void query.refetch();
  };

  const tabItems = [
    { key: "agents", label: `Agents${agentRows.length ? ` (${formatNumber(agentRows.length)})` : ""}` },
    { key: "review", label: `Review queue${reviewItems.length ? ` (${formatNumber(reviewItems.length)})` : ""}` },
  ];

  return (
    <div className="mx-auto max-w-6xl space-y-4 p-6">
      <div className="flex flex-wrap items-center gap-2">
        <h1 className="text-base font-semibold text-slate-100">{reviewPath ? "Review queue" : "Agent operations"}</h1>
        <Badge variant="slate">{formatNumber(activeAgentCount)} active</Badge>
        <Badge variant="purple">{formatNumber(reviewItems.length)} awaiting review</Badge>
        <div className="ml-auto flex gap-2">
          <Button size="sm" variant="ghost" onClick={reload}>
            Reload
          </Button>
        </div>
      </div>

      <Tabs items={tabItems} value={tab} onChange={setTab} />

      {tab === "agents" ? (
        agentsLoading ? (
          <SkeletonList rows={3} />
        ) : agentsError ? (
          <ErrorState
            title="Could not load agents"
            description={agentsError instanceof Error ? agentsError.message : undefined}
            onRetry={() => {
              void identitiesQuery.refetch();
              void agentsQuery.refetch();
            }}
          />
        ) : agentRows.length === 0 ? (
          <EmptyState
            title="No agent identities"
            description="Register an agent in the Agent Registry to see its presence and current work here."
          />
        ) : (
          <div {...listIntent} className="grid gap-4 md:grid-cols-2 xl:grid-cols-3">
            {agentRows.map((row) => (
              <AgentCard
                key={row.identity.id}
                row={row}
                capabilityByKey={capabilityByKey}
                onOpenTask={setDrawerTaskId}
              />
            ))}
          </div>
        )
      ) : reviewLoading ? (
        <SkeletonList rows={4} />
      ) : reviewError ? (
        <ErrorState
          title="Could not load the review queue"
          description={reviewError instanceof Error ? reviewError.message : undefined}
          onRetry={reload}
        />
      ) : (
        <ReviewQueue
          items={reviewItems}
          identityId={identityId}
          nameOf={nameOf}
          onOpenTask={setDrawerTaskId}
          queueLoading={reviewQueueQuery.isLoading}
          queueError={reviewQueueQuery.error}
          onRetryQueue={() => void reviewQueueQuery.refetch()}
        />
      )}

      <TaskDrawer taskId={drawerTaskId} onClose={() => setDrawerTaskId(null)} />
    </div>
  );
}

// ------------------------------------------------------------------ agent card

interface AgentCardProps {
  row: AgentRow;
  capabilityByKey: Map<string, { name: string; description?: string }>;
  onOpenTask: (taskId: string) => void;
}

function AgentCard({ row, capabilityByKey, onOpenTask }: AgentCardProps) {
  const { identity, profile, running, currentTasks, assignedCount } = row;
  const presence = presenceOf(profile, running.length);
  const displayName = identity.display_name || identity.username || identity.id;
  const activeTasks = profile?.active_tasks ?? running.length;
  const maxTasks = profile?.max_concurrent_tasks ?? 0;
  const capacity = maxTasks > 0 ? Math.min(100, Math.round((activeTasks / maxTasks) * 100)) : 0;

  return (
    <Card className="flex flex-col p-4">
      <div className="flex items-start gap-2">
        <span className="flex h-8 w-8 shrink-0 items-center justify-center rounded-full bg-indigo-600/30 text-xs font-semibold text-indigo-200">
          {initialsOf(displayName)}
        </span>
        <div className="min-w-0 flex-1">
          <p className="truncate text-sm font-medium text-slate-100">{displayName}</p>
          <p className="truncate text-[11px] text-slate-400">
            @{identity.username ?? shortId(identity.id)} · {profile?.provider ?? "unknown"}/{profile?.model ?? "?"}
          </p>
        </div>
        <span className="flex items-center gap-1.5 rounded-full border border-slate-700 px-2 py-0.5 text-[10px] text-slate-300">
          <span aria-hidden="true" className={cn("h-1.5 w-1.5 rounded-full", presenceDot[presence.tone])} />
          {presence.label}
        </span>
      </div>

      <div className="mt-3">
        <div className="flex items-center justify-between text-[10px] uppercase tracking-wide text-slate-400">
          <span>Capacity</span>
          <span>
            {formatNumber(activeTasks)}/{maxTasks ? formatNumber(maxTasks) : "∞"} tasks · {formatNumber(running.length)} running
          </span>
        </div>
        <div className="mt-1 h-1.5 overflow-hidden rounded bg-slate-800">
          <div
            className={cn("h-full rounded", maxTasks > 0 && activeTasks >= maxTasks ? "bg-amber-400" : "bg-indigo-400")}
            style={{ width: `${capacity}%` }}
          />
        </div>
      </div>

      <div className="mt-3">
        <p className="text-[10px] uppercase tracking-wide text-slate-400">Capabilities</p>
        <div className="mt-1 flex flex-wrap gap-1">
          {(profile?.capabilities ?? []).length === 0 ? (
            <span className="text-xs text-slate-500">None declared</span>
          ) : (
            (profile?.capabilities ?? []).map((key) => {
              const capability = capabilityByKey.get(key);
              return (
                <Badge key={key} variant="blue" title={capability?.description}>
                  {capability?.name ?? key}
                </Badge>
              );
            })
          )}
        </div>
      </div>

      <div className="mt-3 flex-1">
        <p className="text-[10px] uppercase tracking-wide text-slate-400">Current tasks</p>
        {currentTasks.length === 0 ? (
          <p className="mt-1 text-xs text-slate-500">No active tasks.</p>
        ) : (
          <ul className="mt-1 space-y-1">
            {currentTasks.map((task) => (
              <li key={task.id} data-prefetch-id={task.id}>
                <button
                  type="button"
                  onClick={() => onOpenTask(task.id)}
                  className="flex w-full items-center gap-2 rounded px-1.5 py-1 text-left hover:bg-slate-800/70"
                >
                  <span className="text-[10px] text-slate-500">#{task.number}</span>
                  <span className="min-w-0 flex-1 truncate text-xs text-slate-200">{task.title}</span>
                  <Badge variant={stateVariant(task.state_key)}>{task.state_key}</Badge>
                </button>
              </li>
            ))}
          </ul>
        )}
        {assignedCount > currentTasks.length ? (
          <p className="mt-1 text-[10px] text-slate-500">+{formatNumber(assignedCount - currentTasks.length)} more assigned</p>
        ) : null}
      </div>

      <p className="mt-3 border-t border-slate-800 pt-2 text-[10px] text-slate-500">
        {profile?.runtime ?? "runtime unknown"}
        {profile?.max_concurrent_executions ? ` · ${formatNumber(profile.max_concurrent_executions)} max executions` : ""}
        {identity.status && identity.status !== "active" ? ` · identity ${identity.status}` : ""}
      </p>
    </Card>
  );
}
