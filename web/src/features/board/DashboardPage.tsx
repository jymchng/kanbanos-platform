import { useMemo } from "react";
import { Link, useParams } from "react-router-dom";
import { useQueries, useQuery } from "@tanstack/react-query";
import {
  getBoardSnapshot,
  getSessionIdentity,
  getWorkspace,
  listActivity,
  listBoards,
  listIdentities,
  listTasks,
} from "@/lib/api";
import { Card, CardContent, CardHeader, CardTitle } from "@/components/ui/Card";
import { EmptyState } from "@/components/ui/EmptyState";
import { Skeleton } from "@/components/ui/Skeleton";

function formatWhen(iso?: string | null): string {
  if (!iso) return "";
  const date = new Date(iso);
  if (Number.isNaN(date.getTime())) return "";
  return date.toLocaleString();
}

function formatRelative(iso?: string | null): string {
  if (!iso) return "";
  const then = new Date(iso).getTime();
  if (Number.isNaN(then)) return "";
  const diffSeconds = Math.max(0, Math.floor((Date.now() - then) / 1000));
  if (diffSeconds < 60) return "just now";
  if (diffSeconds < 3600) return `${Math.floor(diffSeconds / 60)}m ago`;
  if (diffSeconds < 86400) return `${Math.floor(diffSeconds / 3600)}h ago`;
  return `${Math.floor(diffSeconds / 86400)}d ago`;
}

export default function DashboardPage() {
  const params = useParams();
  const workspaceId = params.workspaceId ?? "";

  const identity = getSessionIdentity();

  const workspaceQuery = useQuery({
    queryKey: ["workspace", workspaceId],
    queryFn: () => getWorkspace(workspaceId),
    enabled: workspaceId !== "",
  });
  const boardsQuery = useQuery({
    queryKey: ["boards", workspaceId],
    queryFn: () => listBoards(workspaceId),
    enabled: workspaceId !== "",
  });
  const activityQuery = useQuery({
    queryKey: ["activity", workspaceId],
    queryFn: () => listActivity({ workspace_id: workspaceId, limit: 8 }),
    enabled: workspaceId !== "",
  });
  const identitiesQuery = useQuery({
    queryKey: ["identities"],
    queryFn: () => listIdentities({ limit: 500 }),
  });
  const myTasksQuery = useQuery({
    queryKey: ["tasks", "mine", workspaceId, identity?.id ?? ""],
    queryFn: () => listTasks({ workspace_id: workspaceId, assignee: identity ? [identity.id] : undefined, limit: 1 }),
    enabled: workspaceId !== "" && !!identity,
  });

  const boards = boardsQuery.data ?? [];

  const snapshots = useQueries({
    queries: boards.slice(0, 12).map((board) => ({
      queryKey: ["board-snapshot", board.id],
      queryFn: () => getBoardSnapshot(board.id),
    })),
  });

  const nameById = useMemo(() => {
    const map = new Map<string, string>();
    for (const item of identitiesQuery.data ?? []) {
      map.set(item.id, item.display_name || item.username || item.id);
    }
    return map;
  }, [identitiesQuery.data]);

  const displayName = (id: string) => nameById.get(id) ?? id;

  return (
    <div className="mx-auto max-w-6xl space-y-6 p-6">
      <div>
        <h1 className="text-lg font-semibold text-slate-100">
          {workspaceQuery.data?.name ?? "Workspace"}
        </h1>
        {workspaceQuery.data?.description ? (
          <p className="mt-0.5 text-sm text-slate-500">{workspaceQuery.data.description}</p>
        ) : null}
      </div>

      <div className="grid gap-4 sm:grid-cols-3">
        <Card>
          <CardContent>
            <p className="text-xs uppercase tracking-wide text-slate-500">Boards</p>
            <p className="mt-1 text-2xl font-semibold text-slate-100">{boardsQuery.data?.total ?? 0}</p>
          </CardContent>
        </Card>
        <Card>
          <CardContent>
            <p className="text-xs uppercase tracking-wide text-slate-500">My open tasks</p>
            <p className="mt-1 text-2xl font-semibold text-slate-100">{myTasksQuery.data?.total ?? 0}</p>
          </CardContent>
        </Card>
        <Card>
          <CardContent>
            <p className="text-xs uppercase tracking-wide text-slate-500">Total cards on boards</p>
            <p className="mt-1 text-2xl font-semibold text-slate-100">
              {snapshots.reduce((sum, snapshot) => sum + (snapshot.data?.total ?? 0), 0)}
            </p>
          </CardContent>
        </Card>
      </div>

      <section>
        <h2 className="mb-3 text-sm font-semibold uppercase tracking-wide text-slate-400">Boards</h2>
        {boardsQuery.isLoading ? (
          <div className="grid gap-4 sm:grid-cols-2 lg:grid-cols-3">
            {Array.from({ length: 3 }).map((_, index) => (
              <div key={index} className="rounded-lg border border-slate-800 bg-slate-900/70 p-4">
                <Skeleton className="h-4 w-1/2" />
                <Skeleton className="mt-3 h-3 w-full" />
                <Skeleton className="mt-2 h-3 w-2/3" />
              </div>
            ))}
          </div>
        ) : boards.length === 0 ? (
          <EmptyState title="No boards yet" description="Create a board in the Board Designer to get started." />
        ) : (
          <div className="grid gap-4 sm:grid-cols-2 lg:grid-cols-3">
            {boards.map((board, index) => {
              const snapshot = snapshots[index]?.data;
              return (
                <Link key={board.id} to={`/workspaces/${workspaceId}/boards/${board.id}`} className="group">
                  <Card className="h-full transition-colors group-hover:border-indigo-700/60">
                    <CardHeader>
                      <CardTitle className="group-hover:text-indigo-300">{board.name}</CardTitle>
                      {board.description ? (
                        <p className="mt-0.5 line-clamp-1 text-xs text-slate-500">{board.description}</p>
                      ) : null}
                    </CardHeader>
                    <CardContent className="space-y-2">
                      <div className="flex items-center justify-between text-xs text-slate-400">
                        <span>{snapshot ? `${snapshot.columns.length} columns` : "..."}</span>
                        <span>{snapshot ? `${snapshot.total} cards` : ""}</span>
                      </div>
                      {snapshot ? (
                        <div className="flex flex-wrap gap-1">
                          {snapshot.columns.slice(0, 5).map((column) => (
                            <span
                              key={column.column.key}
                              className="rounded border border-slate-700 bg-slate-800/80 px-1.5 py-0.5 text-[10px] text-slate-400"
                            >
                              {column.column.label} · {column.cards.length}
                            </span>
                          ))}
                          {snapshot.columns.length > 5 ? (
                            <span className="rounded px-1 py-0.5 text-[10px] text-slate-500">
                              +{snapshot.columns.length - 5}
                            </span>
                          ) : null}
                        </div>
                      ) : null}
                    </CardContent>
                  </Card>
                </Link>
              );
            })}
          </div>
        )}
      </section>

      <section>
        <h2 className="mb-3 text-sm font-semibold uppercase tracking-wide text-slate-400">Recent activity</h2>
        <Card>
          {activityQuery.isLoading ? (
            <CardContent>
              <div className="space-y-2">
                {Array.from({ length: 4 }).map((_, index) => (
                  <Skeleton key={index} className="h-8 w-full" />
                ))}
              </div>
            </CardContent>
          ) : (activityQuery.data ?? []).length === 0 ? (
            <CardContent>
              <p className="text-xs text-slate-500">No recent activity in this workspace.</p>
            </CardContent>
          ) : (
            <div className="divide-y divide-slate-800">
              {(activityQuery.data ?? []).map((event) => (
                <div key={event.id} className="flex items-center justify-between gap-3 px-4 py-2.5">
                  <div className="min-w-0">
                    <p className="truncate text-xs text-slate-300">
                      <span className="font-medium text-slate-200">{displayName(event.actor_id)}</span>{" "}
                      {event.action.replace(/_/g, " ")}{" "}
                      <span className="text-slate-500">
                        {event.resource_type} {event.resource_id.slice(0, 8)}
                      </span>
                    </p>
                    <p className="mt-0.5 text-[10px] text-slate-400">{formatWhen(event.at)}</p>
                  </div>
                  <span className="shrink-0 text-[10px] text-slate-400">{formatRelative(event.at)}</span>
                </div>
              ))}
            </div>
          )}
        </Card>
      </section>
    </div>
  );
}
