import { lazy, Suspense, useEffect, useMemo, useRef, useState } from "react";
import { formatDate, formatNumber } from "@/lib/format";
import { Link, useParams, useSearchParams } from "react-router-dom";
import { useQuery } from "@tanstack/react-query";
import {
  ApiError,
  createSavedSearch,
  deleteSavedSearch,
  getSessionIdentity,
  listBoards,
  listMilestones,
  listComponents,
  listIdentities,
  listReleaseVersions,
  listSavedSearches,
  listTaskTypes,
  listTasks,
  SavedSearch,
  Task,
} from "@/lib/api";
import { useSearchInput } from "@/lib/useSearchInput";
import { useTerminology } from "@/lib/terminology";
import TaskDrawer from "@/features/task/TaskDrawer";
const CreateTaskDialog = lazy(() =>
  import("@/features/board/CreateTaskDialog").then((m) => ({ default: m.CreateTaskDialog })),
);
import { Badge, priorityVariant, stateVariant } from "@/components/ui/Badge";
import { withDrawerTask } from "./boardTaskParam";
import { groupTasks, TASK_GROUP_OPTIONS, TaskGroupBy } from "./taskGrouping";
import { parseTaskListFilters, writeTaskListFilters } from "./taskListFilters";
import { Button } from "@/components/ui/Button";
import { EmptyState } from "@/components/ui/EmptyState";
import { Input } from "@/components/ui/Input";
import { Select } from "@/components/ui/Select";
import { Skeleton } from "@/components/ui/Skeleton";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/Table";


function isOverdue(iso?: string | null): boolean {
  if (!iso) return false;
  const date = new Date(iso).getTime();
  return !Number.isNaN(date) && date < Date.now();
}

function initialsOf(name: string): string {
  const parts = name.trim().split(/\s+/).filter(Boolean);
  if (parts.length === 0) return "?";
  return (
    parts
      .slice(0, 2)
      .map((part) => part.charAt(0).toUpperCase())
      .join("") || "?"
  );
}

const PRIORITY_OPTIONS = ["critical", "high", "medium", "low"] as const;

export default function TaskListPage() {
  const params = useParams();
  const workspaceId = params.workspaceId ?? "";
  const terms = useTerminology();
  const [searchParams, setSearchParams] = useSearchParams();
  const deepLinkedTaskId = searchParams.get("task");

  const filters = parseTaskListFilters(searchParams);
  const typeFilter = filters.type;
  const stateFilter = filters.state;
  const priorityFilter = filters.priority;
  const blockedFilter = filters.blocked;
  const resolutionFilter = filters.resolution;
  const sortBy = filters.sort;
  const votedOnly = filters.voted;
  const milestoneFilter = filters.milestone;
  const componentFilter = filters.component;
  const affectsFilter = filters.affects;
  const fixFilter = filters.fix;
  const groupBy = filters.group;
  const search = filters.q;
  const identity = getSessionIdentity();
  const updateFilters = (patch: Partial<typeof filters>) =>
    setSearchParams(writeTaskListFilters(searchParams, { ...filters, ...patch }), { replace: true });
  const [activeSavedId, setActiveSavedId] = useState(() => searchParams.get("saved") ?? "");
  const [savedName, setSavedName] = useState("");
  const [savedNotice, setSavedNotice] = useState("");
  const [drawerTaskId, setDrawerTaskId] = useState<string | null>(deepLinkedTaskId);
  const [createOpen, setCreateOpen] = useState(false);

  // Deep links from notifications open the drawer for ?task=<id>.
  useEffect(() => {
    if (deepLinkedTaskId) setDrawerTaskId(deepLinkedTaskId);
  }, [deepLinkedTaskId]);

  // When the drawer closes, focus the card's row by id: a refetch may have
  // replaced the element that opened it.
  const lastOpenedId = useRef<string | null>(null);
  useEffect(() => {
    if (!drawerTaskId && lastOpenedId.current) {
      document.getElementById(`task-link-${lastOpenedId.current}`)?.focus();
    }
    lastOpenedId.current = drawerTaskId;
  }, [drawerTaskId]);

  const closeDrawer = () => {
    setDrawerTaskId(null);
    if (deepLinkedTaskId) {
      const next = new URLSearchParams(searchParams);
      next.delete("task");
      setSearchParams(next, { replace: true });
    }
  };

  const tasksQuery = useQuery({
    queryKey: ["tasks", workspaceId, typeFilter, stateFilter, priorityFilter, blockedFilter, resolutionFilter, sortBy, votedOnly, milestoneFilter, componentFilter, affectsFilter, fixFilter, search.trim()],
    queryFn: ({ signal }) =>
      listTasks({
        workspace_id: workspaceId,
        type: typeFilter ? [typeFilter] : undefined,
        state: stateFilter ? [stateFilter] : undefined,
        priority: priorityFilter ? [priorityFilter] : undefined,
        blocked: blockedFilter === "" ? undefined : blockedFilter === "true",
        resolution: resolutionFilter ? [resolutionFilter] : undefined,
        voted_by: votedOnly && identity ? identity.id : undefined,
        sort: sortBy === "" ? undefined : (sortBy as "priority" | "votes" | "created_at"),
        milestone: milestoneFilter ? [milestoneFilter] : undefined,
        component_id: componentFilter || undefined,
        affects_version_id: affectsFilter || undefined,
        fix_version_id: fixFilter || undefined,
        q: search.trim() || undefined,
        limit: 100,
      }, signal),
    enabled: workspaceId !== "",
    // Keep the rows on screen while a new search or filter loads, but never
    // another workspace's.
    placeholderData: (previous, previousQuery) =>
      previousQuery?.queryKey[1] === workspaceId ? previous : undefined,
  });
  const taskTypesQuery = useQuery({
    queryKey: ["task-types"],
    queryFn: ({ signal }) => listTaskTypes(signal),
  });
  const componentsQuery = useQuery({
    queryKey: ["components", workspaceId],
    queryFn: ({ signal }) => listComponents(workspaceId, signal),
    enabled: workspaceId !== "",
  });
  const versionsQuery = useQuery({
    queryKey: ["release-versions", workspaceId],
    queryFn: ({ signal }) => listReleaseVersions(workspaceId, signal),
    enabled: workspaceId !== "",
  });
  const identitiesQuery = useQuery({
    queryKey: ["identities"],
    queryFn: ({ signal }) => listIdentities({ limit: 500 }, signal),
  });
  const boardsQuery = useQuery({
    queryKey: ["boards", workspaceId],
    queryFn: ({ signal }) => listBoards(workspaceId, signal),
    enabled: workspaceId !== "",
  });
  const milestonesQuery = useQuery({
    queryKey: ["milestones", workspaceId],
    queryFn: ({ signal }) => listMilestones(workspaceId, signal),
    enabled: workspaceId !== "",
  });
  const savedSearchesQuery = useQuery({
    queryKey: ["saved-searches"],
    queryFn: ({ signal }) => listSavedSearches(signal),
  });

  const nameById = useMemo(() => {
    const map = new Map<string, string>();
    for (const item of identitiesQuery.data ?? []) {
      map.set(item.id, item.display_name || item.username || item.id);
    }
    return map;
  }, [identitiesQuery.data]);

  const tasks = tasksQuery.data ?? [];
  const updating = tasksQuery.isPlaceholderData;
  const componentNames = useMemo(
    () => new Map((componentsQuery.data ?? []).map((component) => [component.id, component.name])),
    [componentsQuery.data],
  );
  const versionNames = useMemo(
    () => new Map((versionsQuery.data ?? []).map((version) => [version.id, version.name])),
    [versionsQuery.data],
  );
  const groups = useMemo(
    () => groupTasks(tasks, groupBy, componentNames, versionNames),
    [tasks, groupBy, componentNames, versionNames],
  );

  const stateOptions = useMemo(() => {
    const states = new Set<string>();
    for (const task of tasks) states.add(task.state_key);
    return Array.from(states).sort();
  }, [tasks]);

  const openDrawer = (task: Task) => setDrawerTaskId(task.id);

  const savedSearches = savedSearchesQuery.data?.items ?? [];
  const activeSaved = savedSearches.find((saved) => saved.id === activeSavedId) ?? null;
  const identityId = getSessionIdentity()?.id ?? "";

  const syncUrl = (query: string, savedId: string) => {
    const next = new URLSearchParams(searchParams);
    if (query) next.set("q", query); else next.delete("q");
    if (savedId) next.set("saved", savedId); else next.delete("saved");
    setSearchParams(next, { replace: true });
  };
  const searchInput = useSearchInput(search, (term) => {
    // Editing the text means the applied saved search no longer describes
    // the query.
    setActiveSavedId("");
    syncUrl(term, "");
  });
  const searchText = searchInput.text.trim();
  const applySaved = (saved: SavedSearch) => {
    searchInput.setText(saved.query);
    updateFilters({ q: saved.query });
    setActiveSavedId(saved.id);
    syncUrl(saved.query, saved.id);
  };
  const saveCurrent = async () => {
    if (!savedName.trim() || !searchText) return;
    try {
      const created = await createSavedSearch({ name: savedName.trim(), query: searchText });
      setSavedName("");
      setActiveSavedId(created.id);
      setSavedNotice(`Saved "${created.name}".`);
      await savedSearchesQuery.refetch();
    } catch (e) {
      setSavedNotice(e instanceof Error ? e.message : String(e));
    }
  };
  const removeActiveSaved = async () => {
    if (!activeSaved) return;
    try {
      await deleteSavedSearch(activeSaved.id);
      setActiveSavedId("");
      setSavedNotice(`Deleted "${activeSaved.name}".`);
      await savedSearchesQuery.refetch();
    } catch (e) {
      setSavedNotice(e instanceof Error ? e.message : String(e));
    }
  };
  const copySavedLink = async () => {
    const url = new URL(window.location.href);
    if (searchText) url.searchParams.set("q", searchText); else url.searchParams.delete("q");
    if (activeSavedId) url.searchParams.set("saved", activeSavedId); else url.searchParams.delete("saved");
    try {
      await navigator.clipboard.writeText(url.toString());
      setSavedNotice("Link copied.");
    } catch {
      setSavedNotice(url.toString());
    }
  };

  return (
    <div className="mx-auto max-w-6xl space-y-4 px-4 py-6 md:px-6">
      <div className="flex flex-wrap items-center gap-x-2 gap-y-2">
        <h1 className="truncate text-sm font-bold uppercase tracking-[0.12em] text-slate-200">{terms.task}s</h1>
        <Badge variant="slate">{formatNumber(tasksQuery.data?.total ?? 0)}</Badge>
        <span role="status" className="text-[11px] text-slate-400">
          {updating ? "Updating…" : ""}
        </span>
        <div className="ml-auto grid w-full grid-cols-2 gap-2 sm:flex sm:w-auto sm:flex-wrap sm:items-center">
          <Input
            value={searchInput.text}
            onChange={(event) => searchInput.setText(event.target.value)}
            onKeyDown={searchInput.onKeyDown}
            placeholder="Search tasks..."
            aria-label="Search tasks"
            className="col-span-2 w-full sm:w-52"
          />
          <Select
            value={typeFilter}
            onChange={(event) => updateFilters({ type: event.target.value })}
            className="w-full sm:w-36"
            aria-label="Filter by type"
          >
            <option value="">All types</option>
            {(taskTypesQuery.data ?? []).map((type) => (
              <option key={type.key} value={type.key}>
                {type.name}
              </option>
            ))}
          </Select>
          <Select
            value={stateFilter}
            onChange={(event) => updateFilters({ state: event.target.value })}
            className="w-full sm:w-36"
            aria-label="Filter by state"
          >
            <option value="">All states</option>
            {stateOptions.map((state) => (
              <option key={state} value={state}>
                {state}
              </option>
            ))}
          </Select>
          <Select
            value={priorityFilter}
            onChange={(event) => updateFilters({ priority: event.target.value })}
            className="w-full sm:w-32"
            aria-label="Filter by priority"
          >
            <option value="">All priorities</option>
            {PRIORITY_OPTIONS.map((priority) => (
              <option key={priority} value={priority}>
                {priority}
              </option>
            ))}
          </Select>
          <Select
            value={resolutionFilter}
            onChange={(event) => updateFilters({ resolution: event.target.value })}
            className="w-full sm:w-36"
            aria-label="Filter by resolution"
          >
            <option value="">All resolutions</option>
            <option value="completed">Completed</option>
            <option value="duplicate">Duplicate</option>
            <option value="wont_do">Won’t do</option>
            <option value="cancelled">Cancelled</option>
          </Select>
          <Select
            value={milestoneFilter}
            onChange={(event) => updateFilters({ milestone: event.target.value })}
            className="w-full sm:w-40"
            aria-label="Filter by milestone"
          >
            <option value="">All milestones</option>
            {(milestonesQuery.data ?? []).map((milestone) => (
              <option key={milestone.id} value={milestone.id}>
                {milestone.name}
              </option>
            ))}
          </Select>
          <Select
            value={blockedFilter}
            onChange={(event) => updateFilters({ blocked: event.target.value })}
            className="w-full sm:w-32"
            aria-label="Filter by blocked state"
          >
            <option value="">All cards</option>
            <option value="true">Blocked</option>
            <option value="false">Unblocked</option>
          </Select>
          <Select
            value={sortBy}
            onChange={(event) => updateFilters({ sort: event.target.value })}
            className="w-full sm:w-36"
            aria-label="Sort tasks"
          >
            <option value="">Newest first</option>
            <option value="priority">Priority</option>
            <option value="votes">Most votes</option>
            <option value="created_at">Created date</option>
          </Select>
          <Button
            variant={votedOnly ? "primary" : "secondary"}
            aria-pressed={votedOnly}
            onClick={() => updateFilters({ voted: !filters.voted })}
          >
            Voted by me
          </Button>
          <Select
            value={componentFilter}
            onChange={(event) => updateFilters({ component: event.target.value })}
            className="w-full sm:w-36"
            aria-label="Filter by component"
          >
            <option value="">All components</option>
            {(componentsQuery.data ?? []).map((component) => (
              <option key={component.id} value={component.id}>{component.name}</option>
            ))}
          </Select>
          <Select
            value={affectsFilter}
            onChange={(event) => updateFilters({ affects: event.target.value })}
            className="w-full sm:w-36"
            aria-label="Filter by affects version"
          >
            <option value="">All affects versions</option>
            {(versionsQuery.data ?? []).map((version) => (
              <option key={version.id} value={version.id}>{version.name}</option>
            ))}
          </Select>
          <Select
            value={fixFilter}
            onChange={(event) => updateFilters({ fix: event.target.value })}
            className="w-full sm:w-36"
            aria-label="Filter by fix version"
          >
            <option value="">All fix versions</option>
            {(versionsQuery.data ?? []).map((version) => (
              <option key={version.id} value={version.id}>{version.name}</option>
            ))}
          </Select>
          <Select
            value={groupBy}
            onChange={(event) => updateFilters({ group: event.target.value as TaskGroupBy })}
            className="w-full sm:w-40"
            aria-label="Group tasks"
          >
            {TASK_GROUP_OPTIONS.map((option) => (
              <option key={option.value} value={option.value}>{option.label}</option>
            ))}
          </Select>
          <Button className="col-span-2 shrink-0 sm:col-auto" onClick={() => setCreateOpen(true)}>
            New {terms.task}
          </Button>
        </div>
      </div>

      <div className="flex flex-wrap items-center gap-2 rounded border border-slate-800 bg-slate-900/40 px-3 py-2">
        <span className="text-[10px] font-semibold uppercase tracking-wide text-slate-500">Saved searches</span>
        {savedSearchesQuery.isError ? (
          <span role="status" className="text-[11px] text-red-400">
            Could not load saved searches.{" "}
            <button type="button" className="underline" onClick={() => void savedSearchesQuery.refetch()}>
              Retry
            </button>
          </span>
        ) : null}
        <Select
          aria-label="Saved searches"
          className="w-full sm:w-52"
          value={activeSavedId}
          onChange={(event) => {
            const saved = savedSearches.find((item) => item.id === event.target.value);
            if (saved) applySaved(saved);
            else { setActiveSavedId(""); syncUrl(search, ""); }
          }}
        >
          <option value="">Choose a saved search…</option>
          {savedSearches.map((saved) => (
            <option key={saved.id} value={saved.id}>
              {saved.name}{saved.shared ? " (shared)" : ""}
            </option>
          ))}
        </Select>
        <Input
          aria-label="Saved search name"
          className="w-full sm:w-48"
          placeholder="Name this query…"
          value={savedName}
          onChange={(event) => setSavedName(event.target.value)}
        />
        <Button size="sm" variant="outline" onClick={() => void saveCurrent()} disabled={!savedName.trim() || !searchText}>
          Save search
        </Button>
        <Button size="sm" variant="ghost" onClick={() => void copySavedLink()}>Copy link</Button>
        {activeSaved && activeSaved.owner_id === identityId ? (
          <Button size="sm" variant="ghost" onClick={() => void removeActiveSaved()}>Delete</Button>
        ) : null}
        <span role="status" aria-live="polite" className="text-[11px] text-slate-400">
          {savedNotice}
        </span>
      </div>

      {tasksQuery.isLoading || (updating && tasks.length === 0) ? (
        <div className="space-y-2">
          {Array.from({ length: 6 }).map((_, index) => (
            <Skeleton key={index} className="h-10 w-full" />
          ))}
        </div>
      ) : tasksQuery.isError ? (
        <EmptyState
          title="Could not load tasks"
          description={tasksQuery.error instanceof ApiError ? tasksQuery.error.message : undefined}
        />
      ) : tasks.length === 0 ? (
        <EmptyState
          title="No tasks found"
          description="Adjust the filters or create a new task."
          action={<Button onClick={() => setCreateOpen(true)}>New {terms.task}</Button>}
        />
      ) : (
        <Table aria-busy={updating} className={updating ? "opacity-60" : undefined}>
          <TableHeader>
            <TableRow className="hover:bg-transparent">
              <TableHead className="w-16">#</TableHead>
              <TableHead>Title</TableHead>
              <TableHead className="w-28">Type</TableHead>
              <TableHead className="w-32">State</TableHead>
              <TableHead className="w-28">Priority</TableHead>
              <TableHead className="w-48">Assignees</TableHead>
              <TableHead className="w-28">Resolution</TableHead>
              <TableHead className="w-28">Due</TableHead>
            </TableRow>
          </TableHeader>
          {groups.map((group) => (
          <TableBody key={group.key}>
            {groupBy !== "none" ? (
              <TableRow className="hover:bg-transparent">
                <TableCell colSpan={8} className="font-mono text-[10px] uppercase tracking-wide text-slate-500">
                  {group.label} · {formatNumber(group.tasks.length)}
                </TableCell>
              </TableRow>
            ) : null}
            {group.tasks.map((task) => (
              <TableRow
                key={task.id}
                className="cursor-pointer"
                onClick={(event) => {
                  // The title link and any control in the row act for themselves.
                  if ((event.target as Element).closest("a, button, input, select, label")) return;
                  openDrawer(task);
                }}
              >
                <TableCell className="text-xs text-slate-500">#{task.number}</TableCell>
                <TableCell>
                  <Link
                    id={`task-link-${task.id}`}
                    to={{ search: withDrawerTask(searchParams, task.id).toString() }}
                    onClick={(event) => {
                      if (event.metaKey || event.ctrlKey || event.shiftKey || event.altKey) return;
                      event.preventDefault();
                      openDrawer(task);
                    }}
                    dir="auto"
                    className="block max-w-md truncate rounded font-medium text-slate-100 focus:outline-none focus-visible:ring-2 focus-visible:ring-indigo-500"
                  >
                    {task.title}
                  </Link>
                  {(task.tags ?? []).length > 0 ? (
                    <span className="mt-1 flex flex-wrap gap-1">
                      {(task.tags ?? []).map((tag) => (
                        <Badge key={tag} variant="slate">
                          {tag}
                        </Badge>
                      ))}
                    </span>
                  ) : null}
                </TableCell>
                <TableCell>
                  <Badge variant="indigo">{task.type_key}</Badge>
                </TableCell>
                <TableCell>
                  <Badge variant={stateVariant(task.state_key)}>{task.state_key}</Badge>
                  {task.cancelled_at ? (
                    <Badge variant="red" className="ml-1" title={task.cancel_reason}>
                      cancelled
                    </Badge>
                  ) : null}
                  {task.blocked ? (
                    <Badge variant="amber" className="ml-1" title="An unfinished dependency still blocks this task">
                      blocked
                    </Badge>
                  ) : null}
                </TableCell>
                <TableCell>
                  {task.priority ? (
                    <Badge variant={priorityVariant(task.priority)}>{task.priority}</Badge>
                  ) : (
                    <span className="text-xs text-slate-400">-</span>
                  )}
                </TableCell>
                <TableCell>
                  <div className="flex -space-x-1.5">
                    {(task.assignee_ids ?? []).slice(0, 4).map((id) => (
                      <span
                        key={id}
                        title={nameById.get(id) ?? id}
                        className="flex h-6 w-6 items-center justify-center rounded-full border border-slate-700 bg-slate-800 text-[10px] font-semibold text-slate-300"
                      >
                        {initialsOf(nameById.get(id) ?? id)}
                      </span>
                    ))}
                    {(task.assignee_ids ?? []).length === 0 ? (
                      <span className="text-xs text-slate-400">Unassigned</span>
                    ) : null}
                  </div>
                </TableCell>
                <TableCell className="text-xs text-slate-400">
                  {task.resolution ? (
                    <Badge
                      variant={
                        task.resolution === "completed"
                          ? "green"
                          : task.resolution === "duplicate"
                            ? "blue"
                            : task.resolution === "cancelled"
                              ? "red"
                              : "amber"
                      }
                    >
                      {task.resolution.replace("_", " ")}
                    </Badge>
                  ) : (
                    "-"
                  )}
                </TableCell>
                <TableCell className={isOverdue(task.due_date) ? "text-xs text-red-400" : "text-xs text-slate-500"}>
                  {isOverdue(task.due_date) ? (
                    <span className="mr-1 font-mono text-[10px] uppercase tracking-wide">overdue</span>
                  ) : null}
                  {formatDate(task.due_date) || "-"}
                </TableCell>
              </TableRow>
            ))}
          </TableBody>
          ))}
        </Table>
      )}

      {boardsQuery.isSuccess && (boardsQuery.data?.length ?? 0) === 0 ? (
        <p className="text-xs text-slate-400">
          No boards configured in this workspace; tasks are not placed on a board yet.
        </p>
      ) : null}

      <TaskDrawer taskId={drawerTaskId} onClose={closeDrawer} />
      {createOpen ? (
        <Suspense fallback={null}>
          <CreateTaskDialog open onClose={() => setCreateOpen(false)} workspaceId={workspaceId} />
        </Suspense>
      ) : null}
    </div>
  );
}
