import { lazy, ReactNode, Suspense, useCallback, useEffect, useMemo, useRef, useState, type CSSProperties } from "react";
import { NavLink, Navigate, Outlet, useLocation, useNavigate, useParams } from "react-router-dom";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import {
  getWorkspace,
  getTask,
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
import { useFeatureFlag } from "@/lib/featureFlags";
import { currentTextDirection, drawerEnterOffset } from "./drawerMotion";
import { rememberWorkspaceId } from "@/lib/workspace";
import { RECENT_TASKS_EVENT, readRecentTasks, type RecentTask } from "@/lib/recentTasks";
import { requestToggleBoardFilters } from "@/lib/commandEvents";
import { NotificationBell } from "@/features/notifications/NotificationBell";
import { ConnectionStatus } from "@/features/realtime/ConnectionStatus";
import { ThemeToggle } from "./ThemeToggle";
import { Button } from "@/components/ui/Button";
import { ErrorBoundary } from "@/components/feedback/ErrorBoundary";
import { Select } from "@/components/ui/Select";
import { Toast, type ToastKind } from "@/components/ui/Toast";
const CreateBoardDialog = lazy(() =>
  import("@/features/board/CreateBoardDialog").then((m) => ({ default: m.CreateBoardDialog })),
);
const CreateTaskDialog = lazy(() =>
  import("@/features/board/CreateTaskDialog").then((m) => ({ default: m.CreateTaskDialog })),
);
import { useCanCreateBoard } from "@/features/board/useCanCreateBoard";
import { cn } from "@/components/ui/cn";
const CommandPalette = lazy(() =>
  import("./CommandPalette").then((m) => ({ default: m.CommandPalette })),
);
import { useCommandPaletteHotkey } from "./useCommandPaletteHotkey";
const PrefetchSettingsDialog = lazy(() =>
  import("./PrefetchSettingsDialog").then((m) => ({ default: m.PrefetchSettingsDialog })),
);
import { MAIN_CONTENT_ID, SkipToContent } from "./SkipToContent";
const ShortcutCheatSheet = lazy(() =>
  import("./ShortcutCheatSheet").then((m) => ({ default: m.ShortcutCheatSheet })),
);
const TourOverlay = lazy(() => import("./TourOverlay").then((m) => ({ default: m.TourOverlay })));
import { useTour } from "./useTour";
import { useGlobalShortcuts } from "./useGlobalShortcuts";
import { useRouteAnnouncement } from "./useRouteAnnouncement";
import type { CommandItem } from "./commandPalette";
import { OfflineBanner } from "./OfflineBanner";
import { fetchBoardSnapshot } from "@/features/board/boardSnapshot";
import { snapshotKey } from "@/features/board/useRescheduleCard";
import { usePrefetchOnIntent } from "@/lib/usePrefetchOnIntent";

interface NavEntry {
  to: string;
  label: string;
  end?: boolean;
  /** Warm the destination's data when the user shows intent. */
  prefetch?: () => void;
}

const noop = () => {};

function NavItem({ entry, onNavigate }: { entry: NavEntry; onNavigate?: () => void }) {
  const intent = usePrefetchOnIntent(entry.prefetch ?? noop, { enabled: Boolean(entry.prefetch) });
  return (
    <NavLink
      to={entry.to}
      end={entry.end}
      onClick={onNavigate}
      {...intent}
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

function NavSection({
  title,
  count,
  action,
  children,
}: {
  title: string;
  count?: number;
  action?: ReactNode;
  children: ReactNode;
}) {
  return (
    <div className="px-2 pb-1">
      <div className="flex items-center gap-2 px-2 pb-1 pt-3">
        <span className="font-mono text-[10px] uppercase tracking-label text-slate-500">{title}</span>
        <span aria-hidden className="h-px flex-1 bg-slate-800" />
        {typeof count === "number" ? (
          <span className="font-mono text-[10px] tabular-nums text-slate-600">{count}</span>
        ) : null}
        {action}
      </div>
      <div className="space-y-0.5">{children}</div>
    </div>
  );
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
  const location = useLocation();
  const routeAnnouncement = useRouteAnnouncement(location.pathname);
  const queryClient = useQueryClient();
  const terms = useTerminology();
  const workspaceId = params.workspaceId ?? null;

  const identity = getSessionIdentity();
  const [mobileNavOpen, setMobileNavOpen] = useState(false);
  const mobileNavRef = useRef<HTMLElement>(null);
  const navToggleRef = useRef<HTMLButtonElement>(null);
  const [userMenuOpen, setUserMenuOpen] = useState(false);
  const [createBoardOpen, setCreateBoardOpen] = useState(false);
  const [createTaskOpen, setCreateTaskOpen] = useState(false);
  const [paletteOpen, setPaletteOpen] = useState(false);
  const [shortcutSheetOpen, setShortcutSheetOpen] = useState(false);
  const [prefetchSettingsOpen, setPrefetchSettingsOpen] = useState(false);
  const [recentTasks, setRecentTasks] = useState<RecentTask[]>([]);
  const [toast, setToast] = useState<{ id: number; kind: ToastKind; message: string } | null>(null);

  const tour = useTour();
  const togglePalette = useCallback(() => setPaletteOpen((open) => !open), []);
  useCommandPaletteHotkey(togglePalette);
  const openQuickAdd = useCallback(() => setCreateTaskOpen(true), []);
  const toggleShortcutSheet = useCallback(() => setShortcutSheetOpen((open) => !open), []);
  useGlobalShortcuts({
    onQuickAdd: openQuickAdd,
    onShortcutSheet: toggleShortcutSheet,
    // While a dialog owns the screen its own keys (and text fields) win.
    enabled: !paletteOpen && !createTaskOpen && !shortcutSheetOpen,
  });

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
  // Recently opened tasks are persisted by the task drawer, so the palette
  // shows what this user actually opened instead of the newest updated tasks.
  useEffect(() => {
    if (!workspaceId) {
      setRecentTasks([]);
      return;
    }
    const sync = () => setRecentTasks(readRecentTasks(workspaceId));
    sync();
    window.addEventListener(RECENT_TASKS_EVENT, sync);
    return () => window.removeEventListener(RECENT_TASKS_EVENT, sync);
  }, [workspaceId]);

  useEffect(() => {
    const token = getToken();
    if (token) wsClient.connect(token);
    const off = wsClient.onNotification(() => {
      void queryClient.invalidateQueries({ queryKey: ["notifications"] });
    });
    return off;
  }, [queryClient]);

  useEffect(() => {
    if (!userMenuOpen && !mobileNavOpen) return;
    const onKey = (event: KeyboardEvent) => {
      if (event.key !== "Escape") return;
      setUserMenuOpen(false);
      if (mobileNavOpen) navToggleRef.current?.focus();
      setMobileNavOpen(false);
    };
    window.addEventListener("keydown", onKey);
    return () => window.removeEventListener("keydown", onKey);
  }, [userMenuOpen, mobileNavOpen]);

  // The mobile drawer sits before the header in the DOM, so opening it must
  // move focus into it; otherwise Tab walks past the links into the page.
  useEffect(() => {
    if (!mobileNavOpen) return;
    mobileNavRef.current?.querySelector<HTMLElement>("a, button")?.focus();
  }, [mobileNavOpen]);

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
    ? [
        { to: `/workspaces/${workspaceId}/tasks`, label: `${terms.task}s` },
        { to: `/workspaces/${workspaceId}/triage`, label: "Triage Inbox" },
      ]
    : [];
  const boardEntries: NavEntry[] = workspaceId
    ? (boardsQuery.data ?? []).map((board) => ({
        to: `/workspaces/${workspaceId}/boards/${board.id}`,
        label: board.name,
        prefetch: () => {
          void queryClient.prefetchQuery({
            queryKey: snapshotKey(board.id),
            queryFn: ({ client }) => fetchBoardSnapshot(client, board.id),
          });
        },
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
  const adminFlagsEnabled = useFeatureFlag("admin_feature_flags").enabled;
  const automationEntries: NavEntry[] = workspaceId
    ? [
        { to: `/workspaces/${workspaceId}/automations`, label: "Automations" },
        ...(adminFlagsEnabled
          ? [{ to: `/workspaces/${workspaceId}/feature-flags`, label: "Feature Flags" }]
          : []),
      ]
    : [];
  const agentEntries: NavEntry[] = [
    ...(workspaceId
      ? [
          { to: `/workspaces/${workspaceId}/agent-dashboard`, label: "Agent Dashboard" },
          { to: `/workspaces/${workspaceId}/agents/presence`, label: "Presence & Activity" },
          { to: `/workspaces/${workspaceId}/review-queue`, label: "Review Queue" },
          { to: `/workspaces/${workspaceId}/agents`, label: "Agent Registry", end: true },
        ]
      : []),
    { to: "/agents/messages", label: "Messages" },
    { to: "/agents", label: "Agent Console" },
    { to: "/agents/events", label: "Event Stream" },
  ];
  const settingsEntries: NavEntry[] = workspaceId
    ? [{ to: `/workspaces/${workspaceId}/settings`, label: "Settings" }]
    : [];

  const { canCreate: canCreateBoard } = useCanCreateBoard(workspaceId);

  const isBoardRoute = /\/boards\/[^/]+/.test(location.pathname);
  // Cmd on Apple platforms, Ctrl elsewhere; the palette accepts both.
  const isApplePlatform =
    typeof navigator !== "undefined" && /Mac|iPhone|iPad|iPod/.test(navigator.platform);
  const paletteShortcut = isApplePlatform ? "⌘K" : "Ctrl K";

  const commandItems = useMemo<CommandItem[]>(() => {
    const items: CommandItem[] = [];

    if (workspaceId) {
      items.push({
        id: "action:new-task",
        label: `New ${terms.task}`,
        group: "Actions",
        hint: "Create",
        shortcut: "c",
        keywords: ["create", "add", "task"],
        run: () => setCreateTaskOpen(true),
      });
    }
    items.push({
      id: "action:prefetch-settings",
      label: "Prefetch settings",
      group: "Actions",
      hint: "Preferences",
      keywords: ["prefetch", "cache", "budget", "hover", "telemetry"],
      run: () => setPrefetchSettingsOpen(true),
    });
    items.push({
      id: "action:shortcuts",
      label: "Keyboard shortcuts",
      group: "Actions",
      hint: "Help",
      shortcut: "?",
      keywords: ["keys", "help", "cheat sheet"],
      run: () => setShortcutSheetOpen(true),
    });
    if (isBoardRoute) {
      items.push({
        id: "action:toggle-filters",
        label: "Toggle board filters",
        group: "Actions",
        hint: "Board",
        keywords: ["filter", "panel", "show", "hide"],
        run: requestToggleBoardFilters,
      });
    }

    for (const board of boardsQuery.data ?? []) {
      items.push({
        id: `board:${board.id}`,
        label: board.name,
        group: `${terms.board}s`,
        hint: board.key,
        keywords: ["board", board.key],
        prefetch: () => {
          void queryClient.prefetchQuery({
            queryKey: snapshotKey(board.id),
            queryFn: ({ client }) => fetchBoardSnapshot(client, board.id),
          });
        },
        run: () => navigate(`/workspaces/${workspaceId}/boards/${board.id}`),
      });
    }

    for (const task of recentTasks) {
      items.push({
        id: `task:${task.id}`,
        label: `#${task.number} ${task.title}`,
        group: `Recently opened ${terms.task}s`,
        hint: task.stateKey,
        keywords: ["task", task.stateKey],
        prefetch: () => {
          void queryClient.prefetchQuery({
            queryKey: ["task", task.id],
            queryFn: ({ signal }) => getTask(task.id, signal),
          });
        },
        run: () => navigate(`/workspaces/${workspaceId}/tasks?task=${task.id}`),
      });
    }

    const navigation: Array<[string, string]> = workspaceId
      ? [
          ["Dashboard", `/workspaces/${workspaceId}`],
          [`${terms.task}s`, `/workspaces/${workspaceId}/tasks`],
          ["Hierarchy", `/workspaces/${workspaceId}/hierarchy`],
          ["Automations", `/workspaces/${workspaceId}/automations`],
          ["Settings", `/workspaces/${workspaceId}/settings`],
        ]
      : [
          ["Agent Console", "/agents"],
          ["Messages", "/agents/messages"],
          ["Event Stream", "/agents/events"],
          ["Notifications", "/notifications"],
        ];
    for (const [label, to] of navigation) {
      items.push({
        id: `nav:${to}`,
        label,
        group: "Go to",
        keywords: ["navigate", "page"],
        run: () => navigate(to),
      });
    }

    return items;
  }, [workspaceId, terms.task, terms.board, isBoardRoute, boardsQuery.data, recentTasks, navigate]);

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

  const closeMenus = () => {
    setUserMenuOpen(false);
    setMobileNavOpen(false);
  };

  return (
    <div className="flex h-screen overflow-hidden bg-slate-950 text-slate-100">
      <SkipToContent />
      <p className="sr-only" role="status" aria-live="polite" aria-atomic="true">
        {routeAnnouncement}
      </p>
      {mobileNavOpen ? (
        <div className="fixed inset-0 z-30 bg-black/50 md:hidden" onClick={() => setMobileNavOpen(false)} />
      ) : null}

      <aside
        ref={mobileNavRef}
        style={{ "--drawer-enter-x": drawerEnterOffset(currentTextDirection()) } as CSSProperties}
        className={cn(
          "z-40 flex w-[min(18rem,86vw)] shrink-0 flex-col border-e border-slate-800 bg-slate-900 md:w-64",
          mobileNavOpen ? "fixed inset-y-0 start-0 animate-drawer-in" : "hidden md:flex",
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

        <nav
          aria-label="Primary"
          data-tour="board-navigation"
          className="flex-1 overflow-y-auto py-1"
          onClick={(event) => {
            if (!mobileNavOpen) return;
            const followedLink = (event.target as HTMLElement).closest("a");
            setMobileNavOpen(false);
            // After following a link the drawer is hidden; leave focus on the
            // destination instead of the now-invisible link.
            if (followedLink) window.setTimeout(() => document.getElementById("main-content")?.focus(), 0);
          }}
        >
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
                          isActive ? "text-indigo-600 dark:text-indigo-300" : "text-slate-500 hover:text-slate-300",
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
              count={boardEntries.length}
              action={
                canCreateBoard ? (
                  <button
                    type="button"
                    aria-label="New board"
                    onClick={() => setCreateBoardOpen(true)}
                    className="inline-flex min-h-6 items-center rounded px-1.5 py-0.5 font-mono text-[10px] font-medium uppercase tracking-label text-indigo-500 hover:bg-slate-800 hover:text-indigo-300"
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

        <div className="border-t border-slate-800 px-3 py-2 font-mono text-[10px] uppercase tracking-label text-slate-600">
          <p className="truncate">{identity?.tenant_slug ?? "tenant"} · catalogue</p>
        </div>
      </aside>

      <div className="flex min-w-0 flex-1 flex-col">
        <header className="relative flex min-h-14 shrink-0 flex-wrap items-center gap-2 border-b border-slate-800 bg-slate-900 px-3 py-1 md:gap-3 md:px-4">
          <button
            ref={navToggleRef}
            type="button"
            aria-label="Toggle navigation"
            aria-expanded={mobileNavOpen}
            onClick={() => {
              setMobileNavOpen((open) => !open);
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
              <span className="hidden pr-1 font-mono text-[10px] uppercase tracking-label text-slate-500 lg:inline">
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

          <button
            type="button"
            data-tour="command-palette"
            onClick={() => setPaletteOpen(true)}
            aria-label="Open command palette"
            aria-keyshortcuts="Meta+K Control+K"
            className="flex items-center gap-1.5 rounded border border-slate-800 bg-slate-900 px-1.5 py-1 text-slate-400 transition-colors hover:border-slate-600 hover:text-slate-200 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-indigo-500"
          >
            <svg viewBox="0 0 20 20" fill="none" stroke="currentColor" strokeWidth="1.5" className="h-4 w-4" aria-hidden="true">
              <circle cx="9" cy="9" r="5.5" />
              <path d="M13.5 13.5 17 17" strokeLinecap="round" />
            </svg>
            <kbd className="hidden font-mono text-[10px] uppercase tracking-label lg:inline">{paletteShortcut}</kbd>
          </button>

          {workspaceId ? (
            <button
              type="button"
              data-tour="quick-add"
              onClick={() => setCreateTaskOpen(true)}
              aria-label="Quick add task"
              aria-keyshortcuts="c"
              className="flex h-7 w-7 items-center justify-center rounded border border-slate-800 bg-slate-900 text-slate-400 transition-colors hover:border-slate-600 hover:text-slate-200 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-indigo-500"
            >
              <svg viewBox="0 0 20 20" fill="none" stroke="currentColor" strokeWidth="1.5" className="h-4 w-4" aria-hidden="true">
                <path d="M10 4v12M4 10h12" strokeLinecap="round" />
              </svg>
            </button>
          ) : null}

          <button
            type="button"
            data-tour="shortcut-sheet"
            onClick={() => setShortcutSheetOpen(true)}
            aria-label="Keyboard shortcuts"
            aria-keyshortcuts="?"
            className="flex h-7 w-7 items-center justify-center rounded border border-slate-800 bg-slate-900 font-mono text-[11px] text-slate-400 transition-colors hover:border-slate-600 hover:text-slate-200 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-indigo-500"
          >
            ?
          </button>

          <ThemeToggle />
          <ConnectionStatus />
          <NotificationBell />


          <div className="relative">
            <button
              type="button"
              aria-label="Account menu"
              aria-expanded={userMenuOpen}
              onClick={() => {
                setUserMenuOpen((open) => !open);
              }}
              className="flex items-center gap-2 rounded border border-slate-800 bg-slate-900 px-1.5 py-1 text-xs text-slate-300 hover:border-slate-600"
            >
              <span className="flex h-6 w-6 items-center justify-center rounded-sm border border-indigo-700 bg-indigo-950 font-mono text-[10px] font-bold text-indigo-300">
                {identity?.display_name?.slice(0, 2).toUpperCase() ?? "??"}
              </span>
              <span className="hidden max-w-32 truncate lg:inline">{identity?.display_name ?? "Account"}</span>
            </button>
            {userMenuOpen ? (
              <>
                <button
                  type="button"
                  aria-label="Close account menu"
                  className="fixed inset-0 z-40 cursor-default"
                  onClick={() => setUserMenuOpen(false)}
                />
                <div className="fixed inset-x-2 top-14 z-50 animate-sheet-in rounded border border-slate-700 bg-slate-900 p-3 shadow-xl sm:absolute sm:inset-x-auto sm:end-0 sm:top-9 sm:w-64">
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

        <OfflineBanner />

        <main id={MAIN_CONTENT_ID} tabIndex={-1} className="min-h-0 flex-1 overflow-y-auto outline-none" onClick={closeMenus}>
          <ErrorBoundary>
            <Outlet />
          </ErrorBoundary>
        </main>
      </div>

      {createBoardOpen && workspaceId ? (
        <Suspense fallback={null}>
          <CreateBoardDialog
            workspaceId={workspaceId}
            onClose={() => setCreateBoardOpen(false)}
            onCreated={handleBoardCreated}
          />
        </Suspense>
      ) : null}
      {workspaceId && createTaskOpen ? (
        <Suspense fallback={null}>
          <CreateTaskDialog
            open
            onClose={() => setCreateTaskOpen(false)}
            workspaceId={workspaceId}
            onCreated={(task) =>
              setToast({ id: Date.now(), kind: "success", message: `${terms.task} #${task.number} created` })
            }
          />
        </Suspense>
      ) : null}
      {paletteOpen ? (
        <Suspense fallback={null}>
          <CommandPalette open onClose={() => setPaletteOpen(false)} items={commandItems} />
        </Suspense>
      ) : null}
      {shortcutSheetOpen ? (
        <Suspense fallback={null}>
          <ShortcutCheatSheet open onClose={() => setShortcutSheetOpen(false)} />
        </Suspense>
      ) : null}
      {tour.open ? (
        <Suspense fallback={null}>
          <TourOverlay open onClose={tour.close} />
        </Suspense>
      ) : null}
      {prefetchSettingsOpen ? (
        <Suspense fallback={null}>
          <PrefetchSettingsDialog open onClose={() => setPrefetchSettingsOpen(false)} />
        </Suspense>
      ) : null}
      {toast ? (
        <Toast key={toast.id} message={toast.message} kind={toast.kind} onDismiss={() => setToast(null)} />
      ) : null}
    </div>
  );
}
