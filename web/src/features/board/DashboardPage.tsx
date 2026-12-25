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
import { EmptyState } from "@/components/ui/EmptyState";
import { CardContent } from "@/components/ui/Card";
import { Skeleton } from "@/components/ui/Skeleton";
import { AnalyticsPanel } from "@/features/analytics/AnalyticsPanel";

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

function Counter({ label, value, note }: { label: string; value: number | string; note: string }) {
  return (
    <div className="relative border border-slate-800 bg-slate-900 px-4 py-3 shadow-sm">
      <p className="font-mono text-[10px] uppercase tracking-label text-slate-500">{label}</p>
      <div className="mt-1.5 flex items-baseline justify-between gap-3">
        <p className="font-mono text-2xl font-bold leading-none text-slate-100">{value}</p>
        <span aria-hidden className="h-1.5 w-1.5 rotate-45 border border-indigo-700 bg-indigo-950" />
      </div>
      <p className="mt-1.5 text-[11px] leading-4 text-slate-500">{note}</p>
    </div>
  );
}

export default function DashboardPage() {
  const params = useParams();
  const workspaceId = params.workspaceId ?? "";

  const identity = getSessionIdentity();

  const workspaceQuery = useQuery({
    queryKey: ["workspace", workspaceId],
    queryFn: ({ signal }) => getWorkspace(workspaceId, signal),
    enabled: workspaceId !== "",
  });
  const boardsQuery = useQuery({
    queryKey: ["boards", workspaceId],
    queryFn: ({ signal }) => listBoards(workspaceId, signal),
    enabled: workspaceId !== "",
  });
  const activityQuery = useQuery({
    queryKey: ["activity", workspaceId],
    queryFn: ({ signal }) => listActivity({ workspace_id: workspaceId, limit: 8 }, signal),
    enabled: workspaceId !== "",
  });
  const identitiesQuery = useQuery({
    queryKey: ["identities"],
    queryFn: ({ signal }) => listIdentities({ limit: 500 }, signal),
  });
  const myTasksQuery = useQuery({
    queryKey: ["tasks", "mine", workspaceId, identity?.id ?? ""],
    queryFn: ({ signal }) =>
      listTasks(
        { workspace_id: workspaceId, assignee: identity ? [identity.id] : undefined, limit: 1 },
        signal,
      ),
    enabled: workspaceId !== "" && !!identity,
  });

  const boards = boardsQuery.data ?? [];

  const snapshots = useQueries({
    queries: boards.slice(0, 12).map((board) => ({
      queryKey: ["board-snapshot", board.id],
      queryFn: ({ signal }) => getBoardSnapshot(board.id, signal),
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
  const totalCards = snapshots.reduce((sum, snapshot) => sum + (snapshot.data?.total ?? 0), 0);
  const workspace = workspaceQuery.data;

  return (
    <div className="mx-auto max-w-6xl px-4 py-6 md:px-6 md:py-8">
      <header className="border-b border-slate-800 pb-4">
        <div className="flex flex-wrap items-end justify-between gap-3">
          <div className="min-w-0">
            <p className="font-mono text-[10px] uppercase tracking-label text-slate-500">
              Workspace file · {workspaceId.slice(0, 8)}
            </p>
            <h1 className="mt-1 truncate text-2xl font-bold tracking-tight text-slate-100">
              {workspace?.name ?? "Workspace"}
            </h1>
            {workspace?.description ? (
              <p className="mt-1 max-w-2xl text-sm leading-5 text-slate-500">{workspace.description}</p>
            ) : null}
          </div>
          {workspace ? (
            <span className="stamp border-emerald-700 text-emerald-300">{workspace.status}</span>
          ) : null}
        </div>
      </header>

      <div className="mt-5 grid gap-3 sm:grid-cols-3">
        <Counter label="Boards" value={boardsQuery.data?.total ?? 0} note="Open board trays in this workspace." />
        <Counter
          label="My open tasks"
          value={myTasksQuery.data?.total ?? 0}
          note="Cards assigned to you, wherever they sit."
        />
        <Counter label="Cards on boards" value={totalCards} note="Every card filed across the boards." />
      </div>

      <section className="mt-8">
        <div className="flex items-baseline gap-3 border-b border-slate-800 pb-2">
          <h2 className="font-mono text-[11px] font-bold uppercase tracking-label text-slate-400">Boards</h2>
          <span className="h-px flex-1 bg-slate-800" />
          <span className="font-mono text-[10px] tabular-nums text-slate-500">{boards.length}</span>
        </div>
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
          <div className="mt-4">
            <EmptyState title="No boards yet" description="Create a board in the Board Designer to get started." />
          </div>
        ) : (
          <div className="mt-4 grid gap-3 sm:grid-cols-2 lg:grid-cols-3">
            {boards.map((board, index) => {
              const snapshot = snapshots[index]?.data;
              return (
                <Link key={board.id} to={`/workspaces/${workspaceId}/boards/${board.id}`} className="group block">
                  <article className="relative flex h-full flex-col border border-slate-800 bg-slate-900 shadow-sm transition-colors group-hover:border-slate-600">
                    <div className="flex items-center justify-between gap-2 border-b border-slate-800 bg-slate-950/60 px-3 py-1.5">
                      <span className="truncate font-mono text-[10px] uppercase tracking-label text-slate-500">
                        Board · {String(index + 1).padStart(2, "0")}
                      </span>
                      <span aria-hidden className="h-1.5 w-1.5 rotate-45 border border-slate-600 bg-slate-900" />
                    </div>
                    <div className="flex flex-1 flex-col px-3 py-3">
                      <h3 className="truncate text-sm font-semibold text-slate-100 group-hover:text-indigo-600 dark:text-indigo-300">
                        {board.name}
                      </h3>
                      {board.description ? (
                        <p className="mt-0.5 line-clamp-1 text-xs text-slate-500">{board.description}</p>
                      ) : null}
                      <div className="mt-3 flex items-center justify-between font-mono text-[10px] uppercase tracking-wide text-slate-500">
                        <span>{snapshot ? `${snapshot.columns.length} columns` : "…"}</span>
                        <span>{snapshot ? `${snapshot.total} cards` : ""}</span>
                      </div>
                      {snapshot ? (
                        <div className="mt-2 flex flex-wrap gap-1">
                          {snapshot.columns.slice(0, 5).map((column) => (
                            <span
                              key={column.column.key}
                              className="border border-slate-800 bg-slate-950 px-1.5 py-0.5 font-mono text-[10px] uppercase tracking-wide text-slate-500"
                            >
                              {column.column.label} · {column.card_count ?? column.cards.length}
                            </span>
                          ))}
                          {snapshot.columns.length > 5 ? (
                            <span className="px-1 py-0.5 font-mono text-[10px] text-slate-500">
                              +{snapshot.columns.length - 5}
                            </span>
                          ) : null}
                        </div>
                      ) : null}
                    </div>
                  </article>
                </Link>
              );
            })}
          </div>
        )}
      </section>

      <AnalyticsPanel />

      <section className="mt-8">
        <div className="flex items-baseline gap-3 border-b border-slate-800 pb-2">
          <h2 className="font-mono text-[11px] font-bold uppercase tracking-label text-slate-400">Recent activity</h2>
          <span className="h-px flex-1 bg-slate-800" />
          <span className="font-mono text-[10px] uppercase tracking-wide text-slate-500">Ledger</span>
        </div>
        <div className="border-x border-b border-slate-800 bg-slate-900">
          {activityQuery.isLoading ? (
            <CardContent>
              <div className="space-y-2">
                {Array.from({ length: 4 }).map((_, index) => (
                  <Skeleton key={index} className="h-8 w-full" />
                ))}
              </div>
            </CardContent>
          ) : (activityQuery.data ?? []).length === 0 ? (
            <p className="px-4 py-4 text-xs text-slate-500">No recent activity in this workspace.</p>
          ) : (
            <div className="divide-y divide-slate-800">
              {(activityQuery.data ?? []).map((event) => (
                <div key={event.id} className="flex items-center justify-between gap-3 px-4 py-2.5">
                  <div className="min-w-0">
                    <p className="truncate text-xs text-slate-300">
                      <span className="font-semibold text-slate-200">{displayName(event.actor_id)}</span>{" "}
                      {event.action.replace(/_/g, " ")}{" "}
                      <span className="font-mono text-[10px] uppercase tracking-wide text-slate-500">
                        {event.resource_type} {event.resource_id.slice(0, 8)}
                      </span>
                    </p>
                    <p className="mt-0.5 font-mono text-[10px] uppercase tracking-wide text-slate-500">
                      {formatWhen(event.at)}
                    </p>
                  </div>
                  <span className="shrink-0 font-mono text-[10px] uppercase tracking-wide text-slate-400">
                    {formatRelative(event.at)}
                  </span>
                </div>
              ))}
            </div>
          )}
        </div>
      </section>
    </div>
  );
}
