import { ReactNode, useEffect, useMemo, useState } from "react";
import { NavLink, Navigate, Outlet, useNavigate, useParams } from "react-router-dom";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import {
  getWorkspace,
  getToken,
  getSessionIdentity,
  listBoards,
  listWorkspaces,
  searchHierarchy,
  setActiveWorkspace,
  setSessionIdentity,
  setToken,
  Workspace,
} from "@/lib/api";
import type { BoardDefinition } from "@/lib/api";
import { wsClient } from "@/lib/ws";
import { useTerminology } from "@/lib/terminology";
import { rememberWorkspaceId } from "@/lib/workspace";
import { NotificationBell } from "@/features/notifications/NotificationBell";
import { Button } from "@/components/ui/Button";
import { ErrorBoundary } from "@/components/feedback/ErrorBoundary";
import { Select } from "@/components/ui/Select";
import { Toast, type ToastKind } from "@/components/ui/Toast";
import { CreateBoardDialog } from "@/features/board/CreateBoardDialog";
import { useCanCreateBoard } from "@/features/board/useCanCreateBoard";
import { cn } from "@/components/ui/cn";

interface NavEntry {
  to: string;
  label: string;
  end?: boolean;
}

function NavItem({ entry }: { entry: NavEntry }) {
  return (
    <NavLink
      to={entry.to}
      end={entry.end}
      className={({ isActive }) =>
        cn(
          "block rounded-md border px-3 py-1.5 text-sm transition-colors",
          isActive
            ? "border-indigo-700/50 bg-indigo-600/15 text-indigo-300"
            : "border-transparent text-slate-400 hover:bg-slate-800/70 hover:text-slate-200",
        )
      }
    >
      {entry.label}
    </NavLink>
  );
}

function NavSection({ title, action, children }: { title: string; action?: ReactNode; children: ReactNode }) {
  return (
    <div className="px-2 pb-2">
      <div className="flex items-center justify-between gap-2 px-3 pb-1 pt-3">
        <span className="text-[11px] font-medium uppercase tracking-wider text-slate-500">{title}</span>
        {action}
      </div>
      <div className="space-y-0.5">{children}</div>
    </div>
  );
}

export default function AppShell() {
  const params = useParams();
  const navigate = useNavigate();
  const queryClient = useQueryClient();
  const terms = useTerminology();
  const workspaceId = params.workspaceId ?? null;

  const identity = getSessionIdentity();
  const [mobileNavOpen, setMobileNavOpen] = useState(false);
  const [userMenuOpen, setUserMenuOpen] = useState(false);
  const [createBoardOpen, setCreateBoardOpen] = useState(false);
  const [toast, setToast] = useState<{ id: number; kind: ToastKind; message: string } | null>(null);

  // Header must be set before any workspace-scoped query fires.
  setActiveWorkspace(workspaceId);
  useEffect(() => {
    rememberWorkspaceId(workspaceId);
  }, [workspaceId]);

  const workspacesQuery = useQuery({ queryKey: ["workspaces"], queryFn: listWorkspaces });
  const workspaceQuery = useQuery({
    queryKey: ["workspace", workspaceId],
    queryFn: () => getWorkspace(workspaceId as string),
    enabled: !!workspaceId,
  });
  const boardsQuery = useQuery({
    queryKey: ["boards", workspaceId],
    queryFn: () => listBoards(workspaceId as string),
    enabled: !!workspaceId,
  });
  const rootsQuery = useQuery({
    queryKey: ["hierarchy-roots", workspaceId],
    queryFn: () => searchHierarchy(workspaceId as string, "", { limit: 200 }),
    enabled: !!workspaceId,
  });

  useEffect(() => {
    const token = getToken();
    if (token) wsClient.connect(token);
    const off = wsClient.onNotification(() => {
      void queryClient.invalidateQueries({ queryKey: ["notifications"] });
    });
    return off;
  }, [queryClient]);

  const workspaceOptions = useMemo(() => workspacesQuery.data ?? [], [workspacesQuery.data]);

  const hierarchyRoots = useMemo(
    () => (rootsQuery.data ?? []).filter((node) => node.depth === 0).slice(0, 8),
    [rootsQuery.data],
  );

  const overviewEntry: NavEntry | null = workspaceId
    ? { to: `/workspaces/${workspaceId}`, label: "Dashboard", end: true }
    : null;
  const hierarchyEntry: NavEntry | null = workspaceId
    ? { to: `/workspaces/${workspaceId}/hierarchy`, label: "Hierarchy" }
    : null;
  const taskEntries: NavEntry[] = workspaceId
    ? [{ to: `/workspaces/${workspaceId}/tasks`, label: `${terms.task}s` }]
    : [];
  const boardEntries: NavEntry[] = workspaceId
    ? (boardsQuery.data ?? []).map((board) => ({
        to: `/workspaces/${workspaceId}/boards/${board.id}`,
        label: board.name,
      }))
    : [];
  const configureEntries: NavEntry[] = workspaceId
    ? [
        { to: `/workspaces/${workspaceId}/hierarchy-designer`, label: "Hierarchy Designer" },
        { to: `/workspaces/${workspaceId}/workflow-designer`, label: "Workflow Designer" },
        { to: `/workspaces/${workspaceId}/entity-designer`, label: "Entity Designer" },
        { to: `/workspaces/${workspaceId}/board-designer`, label: "Board Designer" },
      ]
    : [];
  const automationEntries: NavEntry[] = workspaceId
    ? [{ to: `/workspaces/${workspaceId}/automations`, label: "Automations" }]
    : [];
  const agentEntries: NavEntry[] = [
    ...(workspaceId
      ? [
          { to: `/workspaces/${workspaceId}/agent-dashboard`, label: "Agent Dashboard" },
          { to: `/workspaces/${workspaceId}/review-queue`, label: "Review Queue" },
          { to: `/workspaces/${workspaceId}/agents`, label: "Agent Registry" },
        ]
      : []),
    { to: "/agents", label: "Agent Console" },
  ];
  const settingsEntries: NavEntry[] = workspaceId
    ? [{ to: `/workspaces/${workspaceId}/settings`, label: "Settings" }]
    : [];

  const { canCreate: canCreateBoard } = useCanCreateBoard(workspaceId);

  const handleWorkspaceChange = (nextId: string) => {
    if (!nextId) return;
    navigate(`/workspaces/${nextId}`);
  };

  // Optimistically put the new board in the sidebar cache and navigate to it
  // before the boards list refetches.
  const handleBoardCreated = (board: BoardDefinition) => {
    queryClient.setQueryData<BoardDefinition[]>(["boards", workspaceId], (current) => {
      const items = current ?? [];
      return items.some((b) => b.id === board.id) ? items : [...items, board];
    });
    setCreateBoardOpen(false);
    setToast({ id: Date.now(), kind: "success", message: `Board "${board.name}" created` });
    if (workspaceId) navigate(`/workspaces/${workspaceId}/boards/${board.id}`);
  };

  const handleLogout = () => {
    setToken(null);
    setSessionIdentity(null);
    wsClient.disconnect();
    queryClient.clear();
    navigate("/login", { replace: true });
  };

  if (!getToken()) return <Navigate to="/login" replace />;

  const workspaceLabel = (workspace: Workspace | undefined) =>
    workspace ? `${workspace.name}${workspace.status !== "active" ? ` (${workspace.status})` : ""}` : "";

  return (
    <div className="flex h-screen bg-slate-950 text-slate-100">
      {mobileNavOpen ? (
        <div className="fixed inset-0 z-30 bg-black/60 md:hidden" onClick={() => setMobileNavOpen(false)} />
      ) : null}

      <aside
        className={cn(
          "z-40 flex w-64 shrink-0 flex-col overflow-y-auto border-r border-slate-800 bg-slate-900/60",
          mobileNavOpen ? "absolute inset-y-0 left-0 flex" : "hidden md:flex",
        )}
      >
        <div className="border-b border-slate-800 px-4 py-3">
          <p className="text-sm font-semibold tracking-tight text-indigo-400">KanbanOS</p>
          {workspaceQuery.data ? (
            <p className="mt-0.5 truncate text-xs text-slate-500">{workspaceLabel(workspaceQuery.data)}</p>
          ) : null}
        </div>

        <nav className="flex-1 py-1">
          {overviewEntry ? (
            <NavSection title="Overview">
              <NavItem entry={overviewEntry} />
            </NavSection>
          ) : null}

          {hierarchyEntry ? (
            <NavSection title="Hierarchy">
              <NavItem entry={hierarchyEntry} />
              {hierarchyRoots.length > 0 ? (
                <div className="ml-2 mt-1 space-y-0.5 border-l border-slate-800 pl-2">
                  {hierarchyRoots.map((root) => (
                    <NavLink
                      key={root.id}
                      to={`/workspaces/${workspaceId}/hierarchy?node=${root.id}`}
                      className={({ isActive }) =>
                        cn(
                          "block truncate rounded px-2 py-1 text-xs transition-colors",
                          isActive ? "text-indigo-300" : "text-slate-500 hover:text-slate-300",
                        )
                      }
                    >
                      {root.name}
                    </NavLink>
                  ))}
                </div>
              ) : null}
            </NavSection>
          ) : null}

          {workspaceId && (boardEntries.length > 0 || canCreateBoard) ? (
            <NavSection
              title={`${terms.board}s`}
              action={
                canCreateBoard ? (
                  <button
                    type="button"
                    aria-label="New board"
                    onClick={() => setCreateBoardOpen(true)}
                    className="rounded px-1.5 py-0.5 text-xs font-medium text-indigo-400 hover:bg-slate-800 hover:text-indigo-300"
                  >
                    + New
                  </button>
                ) : null
              }
            >
              {boardEntries.map((entry) => (
                <NavItem key={entry.to} entry={entry} />
              ))}
              {boardEntries.length === 0 ? (
                <p className="px-3 py-1 text-xs text-slate-500">No boards yet.</p>
              ) : null}
            </NavSection>
          ) : null}

          {taskEntries.length > 0 ? (
            <NavSection title="Work">
              {taskEntries.map((entry) => (
                <NavItem key={entry.to} entry={entry} />
              ))}
            </NavSection>
          ) : null}

          {configureEntries.length > 0 ? (
            <NavSection title="Configure">
              {configureEntries.map((entry) => (
                <NavItem key={entry.to} entry={entry} />
              ))}
            </NavSection>
          ) : null}

          {automationEntries.length > 0 ? (
            <NavSection title="Automations">
              {automationEntries.map((entry) => (
                <NavItem key={entry.to} entry={entry} />
              ))}
            </NavSection>
          ) : null}

          <NavSection title="Agents">
            {agentEntries.map((entry) => (
              <NavItem key={entry.to} entry={entry} />
            ))}
          </NavSection>

          {settingsEntries.length > 0 ? (
            <NavSection title="Admin">
              {settingsEntries.map((entry) => (
                <NavItem key={entry.to} entry={entry} />
              ))}
            </NavSection>
          ) : null}
        </nav>
      </aside>

      <div className="flex min-w-0 flex-1 flex-col">
        <header className="flex h-14 shrink-0 items-center gap-3 border-b border-slate-800 px-4">
          <button
            type="button"
            aria-label="Toggle navigation"
            onClick={() => setMobileNavOpen((open) => !open)}
            className="rounded p-1.5 text-slate-400 hover:bg-slate-800 hover:text-slate-200 md:hidden"
          >
            <svg viewBox="0 0 20 20" fill="none" stroke="currentColor" strokeWidth="1.5" className="h-5 w-5">
              <path d="M3 5h14M3 10h14M3 15h14" strokeLinecap="round" />
            </svg>
          </button>

          <Select
            className="w-56"
            aria-label="Workspace"
            value={workspaceId ?? ""}
            onChange={(e) => handleWorkspaceChange(e.target.value)}
          >
            {!workspaceId ? <option value="">Select workspace</option> : null}
            {workspaceOptions.map((workspace) => (
              <option key={workspace.id} value={workspace.id}>
                {workspace.name}
              </option>
            ))}
          </Select>

          <div className="flex-1" />

          <NotificationBell />

          <div className="relative">
            <button
              type="button"
              onClick={() => {
                setUserMenuOpen((open) => !open);
              }}
              className="flex items-center gap-2 rounded-md border border-slate-800 px-2.5 py-1.5 text-xs text-slate-300 hover:bg-slate-800"
            >
              <span className="flex h-6 w-6 items-center justify-center rounded-full bg-indigo-600/30 text-[10px] font-semibold text-indigo-300">
                {identity?.display_name?.slice(0, 2).toUpperCase() ?? "??"}
              </span>
              <span className="max-w-32 truncate">{identity?.display_name ?? "Account"}</span>
            </button>
            {userMenuOpen ? (
              <div className="absolute right-0 top-10 z-50 w-56 rounded-lg border border-slate-800 bg-slate-900 p-3 shadow-xl">
                <p className="text-xs font-medium text-slate-200">{identity?.display_name}</p>
                <p className="mt-0.5 text-xs text-slate-500">
                  {identity?.username ? `@${identity.username}` : identity?.type}
                </p>
                {identity?.tenant_slug ? (
                  <p className="mt-0.5 text-[10px] uppercase tracking-wide text-slate-400">
                    tenant: {identity.tenant_slug}
                  </p>
                ) : null}
                <Button variant="outline" size="sm" className="mt-3 w-full" onClick={handleLogout}>
                  Sign out
                </Button>
              </div>
            ) : null}
          </div>
        </header>

        <main className="min-h-0 flex-1 overflow-y-auto">
          <ErrorBoundary>
            <Outlet />
          </ErrorBoundary>
        </main>
      </div>

      {createBoardOpen && workspaceId ? (
        <CreateBoardDialog
          workspaceId={workspaceId}
          onClose={() => setCreateBoardOpen(false)}
          onCreated={handleBoardCreated}
        />
      ) : null}
      {toast ? (
        <Toast key={toast.id} message={toast.message} kind={toast.kind} onDismiss={() => setToast(null)} />
      ) : null}
    </div>
  );
}
