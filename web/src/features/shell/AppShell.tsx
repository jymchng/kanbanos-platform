import { ReactNode, useEffect, useMemo, useState } from "react";
import { NavLink, Navigate, Outlet, useNavigate, useParams } from "react-router-dom";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import {
  getWorkspace,
  getToken,
  getSessionIdentity,
  listBoards,
  listNotifications,
  listWorkspaces,
  searchHierarchy,
  setActiveWorkspace,
  setSessionIdentity,
  setToken,
  Workspace,
} from "@/lib/api";
import { wsClient } from "@/lib/ws";
import { useTerminology } from "@/lib/terminology";
import { Badge } from "@/components/ui/Badge";
import { Button } from "@/components/ui/Button";
import { Select } from "@/components/ui/Select";
import { cn } from "@/components/ui/cn";

interface NavEntry {
  to: string;
  label: string;
  end?: boolean;
}

function NavItem({ entry, onNavigate }: { entry: NavEntry; onNavigate?: () => void }) {
  return (
    <NavLink
      to={entry.to}
      end={entry.end}
      onClick={onNavigate}
      className={({ isActive }) =>
        cn(
          "group flex items-center gap-2 rounded border px-2 py-1.5 text-[13px] leading-5 transition-colors",
          isActive
            ? "border-slate-800 bg-slate-950 text-slate-100 shadow-sm"
            : "border-transparent text-slate-400 hover:bg-slate-950/60 hover:text-slate-200",
        )
      }
    >
      {({ isActive }) => (
        <>
          <span
            aria-hidden
            className={cn(
              "h-1.5 w-1.5 shrink-0 border",
              isActive ? "border-indigo-600 bg-indigo-600" : "border-slate-700 bg-transparent group-hover:border-slate-500",
            )}
          />
          <span className="truncate">{entry.label}</span>
        </>
      )}
    </NavLink>
  );
}

function NavSection({ title, count, children }: { title: string; count?: number; children: ReactNode }) {
  return (
    <div className="px-2 pb-1">
      <div className="flex items-center gap-2 px-2 pb-1 pt-3">
        <span className="font-mono text-[10px] uppercase tracking-label text-slate-500">{title}</span>
        <span aria-hidden className="h-px flex-1 bg-slate-800" />
        {typeof count === "number" ? (
          <span className="font-mono text-[10px] tabular-nums text-slate-600">{count}</span>
        ) : null}
      </div>
      <div className="space-y-0.5">{children}</div>
    </div>
  );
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

function BrandMark() {
  return (
    <svg viewBox="0 0 24 24" aria-hidden className="h-5 w-5 shrink-0" fill="none">
      <rect x="6.5" y="3.5" width="14" height="17" rx="1" stroke="currentColor" strokeWidth="1.4" className="text-slate-700" />
      <rect x="3.5" y="6.5" width="14" height="17" rx="1" fill="#faf6ea" stroke="currentColor" strokeWidth="1.4" className="text-slate-700" />
      <path d="M6.5 11h8M6.5 14.5h8M6.5 18h5" stroke="#8e2a22" strokeWidth="1.4" strokeLinecap="round" />
    </svg>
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
  const [bellOpen, setBellOpen] = useState(false);
  const [userMenuOpen, setUserMenuOpen] = useState(false);

  // Header must be set before any workspace-scoped query fires.
  setActiveWorkspace(workspaceId);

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
  const unreadQuery = useQuery({
    queryKey: ["notifications", "unread"],
    queryFn: () => listNotifications(true, 50),
  });

  useEffect(() => {
    const token = getToken();
    if (token) wsClient.connect(token);
    const off = wsClient.onNotification(() => {
      void queryClient.invalidateQueries({ queryKey: ["notifications"] });
    });
    return off;
  }, [queryClient]);

  useEffect(() => {
    if (!bellOpen && !userMenuOpen && !mobileNavOpen) return;
    const onKey = (event: KeyboardEvent) => {
      if (event.key !== "Escape") return;
      setBellOpen(false);
      setUserMenuOpen(false);
      setMobileNavOpen(false);
    };
    window.addEventListener("keydown", onKey);
    return () => window.removeEventListener("keydown", onKey);
  }, [bellOpen, userMenuOpen, mobileNavOpen]);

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
    ...(workspaceId ? [{ to: `/workspaces/${workspaceId}/agents`, label: "Agent Registry" }] : []),
    { to: "/agents", label: "Agent Console" },
  ];
  const settingsEntries: NavEntry[] = workspaceId
    ? [{ to: `/workspaces/${workspaceId}/settings`, label: "Settings" }]
    : [];

  const unreadCount = unreadQuery.data?.total ?? 0;

  const handleWorkspaceChange = (nextId: string) => {
    if (!nextId) return;
    navigate(`/workspaces/${nextId}`);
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

  const closeMenus = () => {
    setBellOpen(false);
    setUserMenuOpen(false);
    setMobileNavOpen(false);
  };

  return (
    <div className="flex h-screen overflow-hidden bg-slate-950 text-slate-100">
      {mobileNavOpen ? (
        <div className="fixed inset-0 z-30 bg-black/50 md:hidden" onClick={() => setMobileNavOpen(false)} />
      ) : null}

      <aside
        className={cn(
          "z-40 flex w-[min(18rem,86vw)] shrink-0 flex-col border-r border-slate-800 bg-slate-900 md:w-64",
          mobileNavOpen ? "fixed inset-y-0 left-0 animate-drawer-in" : "hidden md:flex",
        )}
      >
        <div className="border-b border-slate-800 px-3 py-3">
          <div className="flex items-center gap-2">
            <BrandMark />
            <div className="min-w-0">
              <p className="text-sm font-bold uppercase tracking-[0.18em] text-slate-100">KanbanOS</p>
              <p className="truncate font-mono text-[10px] uppercase tracking-label text-slate-500">
                {workspaceQuery.data ? workspaceLabel(workspaceQuery.data) : "Work catalogue"}
              </p>
            </div>
          </div>
        </div>

        <nav className="flex-1 overflow-y-auto py-1" onClick={() => setMobileNavOpen(false)}>
          {overviewEntry ? (
            <NavSection title="Overview">
              <NavItem entry={overviewEntry} />
            </NavSection>
          ) : null}

          {hierarchyEntry ? (
            <NavSection title="Hierarchy">
              <NavItem entry={hierarchyEntry} />
              {hierarchyRoots.length > 0 ? (
                <div className="ml-3 mt-1 space-y-0.5 border-l border-slate-800 pl-2">
                  {hierarchyRoots.map((root) => (
                    <NavLink
                      key={root.id}
                      to={`/workspaces/${workspaceId}/hierarchy?node=${root.id}`}
                      className={({ isActive }) =>
                        cn(
                          "block truncate rounded px-2 py-1 font-mono text-[11px] transition-colors",
                          isActive ? "text-indigo-600" : "text-slate-500 hover:text-slate-300",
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

          {boardEntries.length > 0 ? (
            <NavSection title={`${terms.board}s`} count={boardEntries.length}>
              {boardEntries.map((entry) => (
                <NavItem key={entry.to} entry={entry} />
              ))}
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

        <div className="border-t border-slate-800 px-3 py-2 font-mono text-[10px] uppercase tracking-label text-slate-600">
          <p className="truncate">{identity?.tenant_slug ?? "tenant"} · catalogue</p>
        </div>
      </aside>

      <div className="flex min-w-0 flex-1 flex-col">
        <header className="relative flex h-14 shrink-0 items-center gap-2 border-b border-slate-800 bg-slate-900 px-3 md:gap-3 md:px-4">
          <button
            type="button"
            aria-label="Toggle navigation"
            aria-expanded={mobileNavOpen}
            onClick={() => {
              setMobileNavOpen((open) => !open);
              setBellOpen(false);
              setUserMenuOpen(false);
            }}
            className="rounded p-1.5 text-slate-400 hover:bg-slate-900 hover:text-slate-200 md:hidden"
          >
            <svg viewBox="0 0 20 20" fill="none" stroke="currentColor" strokeWidth="1.5" className="h-5 w-5">
              <path d="M3 5h14M3 10h14M3 15h14" strokeLinecap="round" />
            </svg>
          </button>

          {workspaceId ? (
            <>
              <span className="hidden pr-1 font-mono text-[10px] uppercase tracking-label text-slate-500 md:inline">
                Workspace
              </span>
              <Select
                className="h-8 min-w-0 flex-1 md:w-56 md:flex-none"
                aria-label="Workspace"
                value={workspaceId}
                onChange={(e) => handleWorkspaceChange(e.target.value)}
              >
                {workspaceOptions.map((workspace) => (
                  <option key={workspace.id} value={workspace.id}>
                    {workspace.name}
                  </option>
                ))}
              </Select>
            </>
          ) : (
            <>
              <span className="label-holder">Global console</span>
              <div className="flex-1" />
            </>
          )}

          <div className="hidden flex-1 md:block" />

          <div className="relative">
            <button
              type="button"
              aria-label="Notifications"
              aria-expanded={bellOpen}
              onClick={() => {
                setBellOpen((open) => !open);
                setUserMenuOpen(false);
              }}
              className="relative rounded p-1.5 text-slate-400 hover:bg-slate-900 hover:text-slate-200"
            >
              <svg viewBox="0 0 20 20" fill="none" stroke="currentColor" strokeWidth="1.5" className="h-5 w-5">
                <path
                  d="M10 3a4.5 4.5 0 0 0-4.5 4.5c0 3-1 4-1.5 4.5h12c-.5-.5-1.5-1.5-1.5-4.5A4.5 4.5 0 0 0 10 3zM8.5 15a1.5 1.5 0 0 0 3 0"
                  strokeLinecap="round"
                  strokeLinejoin="round"
                />
              </svg>
              {unreadCount > 0 ? (
                <span className="absolute -right-1 -top-1 flex h-4 min-w-4 -rotate-3 items-center justify-center rounded-sm border border-slate-950 bg-indigo-600 px-1 font-mono text-[9px] font-bold text-white">
                  {unreadCount > 99 ? "99+" : unreadCount}
                </span>
              ) : null}
            </button>
            {bellOpen ? (
              <>
                <button
                  type="button"
                  aria-label="Close notifications"
                  className="fixed inset-0 z-40 cursor-default"
                  onClick={() => setBellOpen(false)}
                />
                <div className="fixed inset-x-2 top-14 z-50 animate-sheet-in rounded border border-slate-700 bg-slate-900 shadow-xl sm:absolute sm:inset-x-auto sm:right-0 sm:top-9 sm:w-80">
                  <div className="flex items-center justify-between gap-2 border-b border-slate-800 px-3 py-2">
                    <span className="font-mono text-[10px] font-bold uppercase tracking-label text-slate-500">
                      Unread notifications
                    </span>
                    <Badge variant="indigo">{unreadCount}</Badge>
                  </div>
                  <div className="max-h-[min(60vh,18rem)] overflow-y-auto">
                    {(unreadQuery.data ?? []).slice(0, 8).map((notification) => (
                      <div
                        key={notification.id}
                        className="border-b border-slate-800 px-3 py-2 last:border-0 hover:bg-slate-950/60"
                      >
                        <p className="text-xs font-semibold leading-4 text-slate-200">{notification.title}</p>
                        {notification.body ? (
                          <p className="mt-0.5 line-clamp-2 text-xs leading-4 text-slate-500">{notification.body}</p>
                        ) : null}
                        <p className="mt-1 font-mono text-[10px] uppercase tracking-wide text-slate-600">
                          {formatRelative(notification.created_at)}
                        </p>
                      </div>
                    ))}
                    {(unreadQuery.data ?? []).length === 0 ? (
                      <p className="px-3 py-4 text-xs text-slate-500">No unread notifications</p>
                    ) : null}
                  </div>
                </div>
              </>
            ) : null}
          </div>

          <div className="relative">
            <button
              type="button"
              aria-label="Account menu"
              aria-expanded={userMenuOpen}
              onClick={() => {
                setUserMenuOpen((open) => !open);
                setBellOpen(false);
              }}
              className="flex items-center gap-2 rounded border border-slate-800 bg-slate-900 px-1.5 py-1 text-xs text-slate-300 hover:border-slate-600"
            >
              <span className="flex h-6 w-6 items-center justify-center rounded-sm border border-indigo-700 bg-indigo-950 font-mono text-[10px] font-bold text-indigo-300">
                {identity?.display_name?.slice(0, 2).toUpperCase() ?? "??"}
              </span>
              <span className="hidden max-w-32 truncate md:inline">{identity?.display_name ?? "Account"}</span>
            </button>
            {userMenuOpen ? (
              <>
                <button
                  type="button"
                  aria-label="Close account menu"
                  className="fixed inset-0 z-40 cursor-default"
                  onClick={() => setUserMenuOpen(false)}
                />
                <div className="fixed inset-x-2 top-14 z-50 animate-sheet-in rounded border border-slate-700 bg-slate-900 p-3 shadow-xl sm:absolute sm:inset-x-auto sm:right-0 sm:top-9 sm:w-64">
                  <p className="text-xs font-semibold text-slate-200">{identity?.display_name}</p>
                  <p className="mt-0.5 font-mono text-[10px] uppercase tracking-wide text-slate-500">
                    {identity?.username ? `@${identity.username}` : identity?.type}
                  </p>
                  {identity?.tenant_slug ? (
                    <p className="mt-1 font-mono text-[10px] uppercase tracking-label text-slate-600">
                      tenant: {identity.tenant_slug}
                    </p>
                  ) : null}
                  <Button variant="outline" size="sm" className="mt-3 w-full" onClick={handleLogout}>
                    Sign out
                  </Button>
                </div>
              </>
            ) : null}
          </div>
        </header>

        <main className="min-h-0 flex-1 overflow-y-auto" onClick={closeMenus}>
          <Outlet />
        </main>
      </div>
    </div>
  );
}
