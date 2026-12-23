import { useEffect, useMemo, useRef, useState } from "react";
import { useParams, useSearchParams } from "react-router-dom";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import { listBoards } from "@/lib/api";
import { wsClient } from "@/lib/ws";
import { ErrorState } from "@/components/ui/ErrorState";
import TaskDrawer from "@/features/task/TaskDrawer";
import { AgentPresencePanel } from "./AgentPresencePanel";
import { BoardActivityFeed } from "./BoardActivityFeed";
import {
  activityFiltersFromSearchParams,
  activityFiltersToSearchParams,
  resolveActivityBoardId,
} from "./presenceActivity";

/** Event types that can change the presence list or the board feed. */
function affectsPresenceOrActivity(type: string): boolean {
  return (
    type === "agent.presence" ||
    type.startsWith("task.") ||
    type.startsWith("comment.") ||
    type.startsWith("board.")
  );
}

/**
 * Agent presence and board activity.
 *
 * Presence comes from GET /agent/presence (tenant-wide heartbeats), activity
 * from GET /boards/{id}/activity (a merged, paginated feed). Both are
 * refreshed live: the page subscribes the shared socket to every event while
 * it is open and invalidates the two queries, debounced so a burst of
 * heartbeats costs one refetch.
 */
export default function PresenceActivityPage() {
  const params = useParams();
  const workspaceId = params.workspaceId ?? "";
  const queryClient = useQueryClient();
  const [searchParams, setSearchParams] = useSearchParams();
  const [drawerTaskId, setDrawerTaskId] = useState<string | null>(null);
  const invalidateTimer = useRef<ReturnType<typeof setTimeout> | null>(null);

  const boardsQuery = useQuery({
    queryKey: ["boards", workspaceId],
    queryFn: () => listBoards(workspaceId),
    enabled: workspaceId !== "",
  });

  const boards = useMemo(() => Array.from(boardsQuery.data ?? []), [boardsQuery.data]);
  const boardIds = useMemo(() => boards.map((board) => board.id), [boards]);
  // The selected board and the feed filters live in the URL, so a reload or a
  // shared link keeps the same feed page.
  const activeBoardId = resolveActivityBoardId(searchParams.get("board"), boardIds);
  const filters = useMemo(() => activityFiltersFromSearchParams(searchParams), [searchParams]);
  const changeBoard = (boardId: string) => {
    const next = new URLSearchParams(searchParams);
    if (boardId) next.set("board", boardId);
    else next.delete("board");
    setSearchParams(next, { replace: true });
  };
  const changeFilters = (next: typeof filters) =>
    setSearchParams(activityFiltersToSearchParams(next, searchParams), { replace: true });

  useEffect(() => {
    // The socket is a tab-wide singleton and nothing else subscribes to domain
    // events, so this page owns the subscription while it is mounted.
    wsClient.subscribe(["all"]);
    const off = wsClient.onEvent((event) => {
      if (!affectsPresenceOrActivity(event.type)) return;
      if (invalidateTimer.current) clearTimeout(invalidateTimer.current);
      invalidateTimer.current = setTimeout(() => {
        invalidateTimer.current = null;
        void queryClient.invalidateQueries({ queryKey: ["agent-presence"] });
        void queryClient.invalidateQueries({ queryKey: ["board-activity"] });
      }, 750);
    });
    return () => {
      off();
      if (invalidateTimer.current) clearTimeout(invalidateTimer.current);
      wsClient.unsubscribe();
    };
  }, [queryClient]);

  return (
    <div className="mx-auto min-w-0 max-w-7xl space-y-4 p-4 md:p-6">
      <header className="min-w-0">
        <h1 className="text-base font-semibold text-slate-100">Presence &amp; activity</h1>
        <p className="mt-0.5 max-w-2xl text-xs leading-5 text-slate-500">
          Who is working right now, and what changed on the board. Presence is tenant-wide; the feed
          follows one board and loads newest first.
        </p>
      </header>

      {boardsQuery.error ? (
        <ErrorState
          title="Could not load boards"
          description={boardsQuery.error instanceof Error ? boardsQuery.error.message : undefined}
          onRetry={() => void boardsQuery.refetch()}
        />
      ) : null}

      <div className="grid min-w-0 grid-cols-1 gap-4 xl:grid-cols-[minmax(0,min(22rem,50%))_minmax(0,1fr)]">
        <AgentPresencePanel onOpenTask={setDrawerTaskId} />
        <BoardActivityFeed
          boards={boards}
          boardsLoading={boardsQuery.isLoading}
          boardId={activeBoardId}
          onBoardChange={changeBoard}
          onOpenTask={setDrawerTaskId}
          filters={filters}
          onFiltersChange={changeFilters}
        />
      </div>

      <TaskDrawer taskId={drawerTaskId} onClose={() => setDrawerTaskId(null)} />
    </div>
  );
}
