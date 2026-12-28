import { DragEvent, MouseEvent as ReactMouseEvent, Suspense, useCallback, useEffect, useMemo, useRef, useState } from "react";
import { lazyPart } from "@/lib/lazyPart";
import { useParams, useSearchParams } from "react-router-dom";
import { drawerTaskFromParams, withDrawerTask } from "./boardTaskParam";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import {
  ApiError,
  archiveTask,
  BoardSnapshot,
  Card as CardData,
  cancelTask,
  ColumnWithCards,
  getSessionIdentity,
  getTask,
  getTaskTransitions,
  isAbortError,
  listComponents,
  listIdentitiesByIds,
  listMilestones,
  listReleaseVersions,
  listTaskTypes,
  listViews,
  restoreTask,
  transitionTask,
  updateTask,
  type Task,
  WorkflowTransition,
} from "@/lib/api";
import { DomainEvent, wsClient } from "@/lib/ws";
import { useOfflineMutation } from "@/lib/offline";
import { TOGGLE_BOARD_FILTERS_EVENT } from "@/lib/commandEvents";
import { useEvent } from "@/lib/useEvent";
import { useIdleWarmup, type IdleWarmupJob } from "@/lib/idlePrefetch";
import { useTerminology } from "@/lib/terminology";
import { useFeatureFlag } from "@/lib/featureFlags";
import { useDebouncedValue } from "@/lib/useDebouncedValue";
import { BOARD_CARD_HELP } from "./boardCardShortcuts";
import { copyText } from "@/lib/clipboard";
const TaskDrawer = lazyPart(() => import("@/features/task/TaskDrawer"));
import { CancelTaskDialog } from "@/features/task/CancelTaskDialog";
import { CreateTaskDialog } from "@/features/board/CreateTaskDialog";
import { AssignCardDialog } from "./AssignCardDialog";
import { TaskCreatedToast } from "./TaskCreatedToast";
import { Button } from "@/components/ui/Button";
import { EmptyState } from "@/components/ui/EmptyState";
import { Toast } from "@/components/ui/Toast";
import { formatNumber } from "@/lib/format";
import { BoardCard, KeyboardMoveDirection } from "./BoardCard";
import { BulkActionBar } from "./BulkActionBar";
import { TruncatedBoardNotice } from "./TruncatedBoardNotice";
import { useBoardFilterSearch } from "./useBoardFilterSearch";
import { useRolesLack } from "./useRolesLack";
import { ActionHistoryPanel } from "./ActionHistoryPanel";
import { BulkUndoToast } from "./BulkUndoToast";
import { InlineUndoToast } from "./InlineUndoToast";
import { BulkAction, BulkOutcome, BulkRedoOutcome, BulkUndoStep, runBulkAction, runBulkRedo, runBulkUndo } from "./bulkActions";
import { selectRange, toggleAllSelection, toggleSelection } from "./cardSelection";
import { useBulkUndo } from "./useBulkUndo";
import { useRedoWindow } from "./useRedoWindow";
import { useActionHistory } from "./useActionHistory";
import { useHistoryShortcuts } from "./useHistoryShortcuts";
import { BoardColumn } from "./BoardColumn";
const BoardListView = lazyPart(() => import("./BoardListView").then((m) => ({ default: m.BoardListView })));
const WorkloadView = lazyPart(() => import("./WorkloadView").then((m) => ({ default: m.WorkloadView })));
const DependencyGraphView = lazyPart(() => import("./DependencyGraphView").then((m) => ({ default: m.DependencyGraphView })));
import { GRAPH_FILTER_PARAM_KEYS } from "./dependencyGraphFilters";
import { GRAPH_SNAPSHOT_PARAM_KEYS } from "./dependencySnapshot";
import { BoardSkeleton } from "./BoardSkeleton";
import { BoardToolbar } from "./BoardToolbar";
import { HiddenTriageNotice } from "./HiddenTriageNotice";
import { CyclePanel } from "./CyclePanel";
import { CardMoveMenu } from "./CardMoveMenu";
import { VirtualizedCardList } from "./VirtualizedCardList";
import { patchCardInSnapshot, snapshotKey, updateSnapshots, useRescheduleCard } from "./useRescheduleCard";
import { useQuickEditCard, type QuickEditPatch } from "./useQuickEditCard";
import { useMoveCard } from "./useMoveCard";
import { fetchBoardSnapshot, invalidateBoardSnapshot } from "./boardSnapshot";
import { useToastQueue } from "./useToastQueue";
import {
  BoardFilters,
  UNASSIGNED,
  countActiveFilters,
  emptyFilters,
  filtersFromSearchParams,
  filtersToSearchParams,
  hasFilterParams,
  matchesFilters,
  readDefaultView,
  writeDefaultView,
} from "./boardFilters";
import { BoardViewOption, useBoardSavedViews, viewsKey } from "./useBoardSavedViews";
import { SavedViewsMenu } from "./SavedViewsMenu";
import { FilterPresets } from "./FilterPresets";
import { ColumnPreferencesMenu } from "./ColumnPreferencesMenu";
import { useColumnPreferences } from "./useColumnPreferences";
import { visibleItems } from "./columnPreferences";
const SwimlaneBoard = lazyPart(() => import("./SwimlaneBoard").then((m) => ({ default: m.SwimlaneBoard })));
import { readSwimlane, SwimlaneGroup, writeSwimlane } from "./swimlanes";
import { agingPreset, AgingThresholds, readAgingThresholds, writeAgingThresholds } from "./aging";
import { readWipThresholds, WipThresholds, writeWipThresholds } from "./wipWarnings";
import {
  allowedViewModes,
  resolveViewMode,
  readPresentation,
  writePresentation,
  BoardViewMode,
} from "./boardViews";
const CalendarView = lazyPart(() => import("@/features/calendar/CalendarView").then((m) => ({ default: m.CalendarView })));

const PRIORITIES = ["critical", "high", "medium", "low"];

interface MoveMenuState {
  card: CardData;
  options: WorkflowTransition[];
}


/** The drawer, and the lazily imported timeline inside it, mount only on demand. */
function TaskDrawerMount({ taskId, onClose }: { taskId: string | null; onClose: () => void }) {
  if (!taskId) return null;
  return (
    <Suspense fallback={null}>
      <TaskDrawer taskId={taskId} onClose={onClose} />
    </Suspense>
  );
}

function BoardViewFallback() {
  return <div className="flex flex-1 items-center justify-center p-6 text-xs text-slate-500">Loading view…</div>;
}

export default function BoardPage() {
  const params = useParams();
  const workspaceId = params.workspaceId ?? "";
  const boardId = params.boardId ?? "";
  const queryClient = useQueryClient();
  const terms = useTerminology();
  const [searchParams, setSearchParams] = useSearchParams();
  const sessionIdentity = getSessionIdentity();
  const identityId = sessionIdentity?.id ?? "";

  const [filters, setFilters] = useState<BoardFilters>(() => filtersFromSearchParams(searchParams));
  const [filterPanelOpen, setFilterPanelOpen] = useState(false);
  const [activeViewId, setActiveViewId] = useState<string | null>(() => searchParams.get("view"));
  const [defaultViewId, setDefaultViewId] = useState<string | null>(() => readDefaultView(boardId, identityId));
  const [drawerTaskId, setDrawerTaskId] = useState<string | null>(() => drawerTaskFromParams(searchParams));
  const [draggingCardId, setDraggingCardId] = useState<string | null>(null);
  const [dragOverColumn, setDragOverColumn] = useState<string | null>(null);
  const [assignCard, setAssignCard] = useState<CardData | null>(null);
  const [createdTask, setCreatedTask] = useState<Task | null>(null);
  const [moveMenu, setMoveMenu] = useState<MoveMenuState | null>(null);
  const [cancelCard, setCancelCard] = useState<CardData | null>(null);
  const { toast, pushToast: showToast, dismissToast } = useToastQueue();
  const [announcement, setAnnouncement] = useState("");
  const [createOpen, setCreateOpen] = useState(false);
  // Multi-select lives here, keyed by card id, so virtualized rows can mount
  // and unmount without losing what is selected.
  const [selectedCardIds, setSelectedCardIds] = useState<Set<string>>(() => new Set());
  const [bulkOutcomes, setBulkOutcomes] = useState<BulkOutcome[]>([]);
  const [redoOutcomes, setRedoOutcomes] = useState<BulkRedoOutcome[]>([]);
  const selectionAnchor = useRef<string | null>(null);
  const {
    entries: historyEntries,
    push: pushHistory,
    recordConflicts: recordHistoryConflicts,
    remove: removeHistoryEntry,
    clear: clearHistory,
  } = useActionHistory(boardId);

  // Swimlane grouping is remembered per board and saved view. The ref skips
  // writing the old grouping into the newly selected view's slot.
  const swimlaneViewKey = activeViewId ?? "default";
  const swimlanesEnabled = useFeatureFlag("board_swimlanes").enabled;
  const [swimlaneBy, setSwimlaneBy] = useState<SwimlaneGroup>(() => readSwimlane(boardId, swimlaneViewKey));
  const swimlaneScope = useRef(`${boardId}:${swimlaneViewKey}`);
  useEffect(() => {
    const scope = `${boardId}:${swimlaneViewKey}`;
    if (swimlaneScope.current === scope) return;
    swimlaneScope.current = scope;
    setSwimlaneBy(readSwimlane(boardId, swimlaneViewKey));
  }, [boardId, swimlaneViewKey]);
  const changeSwimlane = (group: SwimlaneGroup) => {
    setSwimlaneBy(group);
    writeSwimlane(boardId, swimlaneViewKey, group);
  };

  // Alert thresholds are browser preferences per board, like the default view.
  const [agingThresholds, setAgingThresholds] = useState<AgingThresholds>(() => readAgingThresholds(boardId));
  const [wipThresholds, setWipThresholds] = useState<WipThresholds>(() => readWipThresholds(boardId));
  const alertScope = useRef(boardId);
  useEffect(() => {
    if (alertScope.current === boardId) return;
    alertScope.current = boardId;
    setAgingThresholds(readAgingThresholds(boardId));
    setWipThresholds(readWipThresholds(boardId));
  }, [boardId]);
  const changeAgingWarn = (hours: number) => {
    const next = agingPreset(hours);
    setAgingThresholds(next);
    writeAgingThresholds(boardId, next);
  };
  const changeWipWarn = (ratio: number) => {
    const next = { ...wipThresholds, warnRatio: ratio };
    setWipThresholds(next);
    writeWipThresholds(boardId, next);
  };

  // The command palette lives in AppShell; it asks this page to toggle the
  // filter panel through a window event.
  useEffect(() => {
    const toggle = () => setFilterPanelOpen((open) => !open);
    window.addEventListener(TOGGLE_BOARD_FILTERS_EVENT, toggle);
    return () => window.removeEventListener(TOGGLE_BOARD_FILTERS_EVENT, toggle);
  }, []);

  const announce = useCallback((message: string) => setAnnouncement(message), []);
  const focusCard = useCallback((cardId: string) => {
    window.setTimeout(() => {
      document.querySelector<HTMLElement>(`[data-card-id="${cardId}"]`)?.focus();
    }, 0);
  }, []);

  // Aborts imperative fetches started by this page when the board route
  // changes or the page unmounts. Query hooks get the same treatment from
  // React Query's own per-query signal.
  const routeAbortRef = useRef<AbortController | null>(null);
  useEffect(() => {
    const controller = new AbortController();
    routeAbortRef.current = controller;
    return () => {
      controller.abort();
      if (routeAbortRef.current === controller) routeAbortRef.current = null;
    };
  }, [boardId]);

  const snapshotQuery = useQuery({
    queryKey: snapshotKey(boardId),
    queryFn: ({ client, signal }) => fetchBoardSnapshot(client, boardId, signal),
    enabled: boardId !== "",
  });
  const componentsQuery = useQuery({
    queryKey: ["components", workspaceId],
    queryFn: ({ signal }) => listComponents(workspaceId, signal),
    enabled: workspaceId !== "",
  });
  const releaseVersionsQuery = useQuery({
    queryKey: ["release-versions", workspaceId],
    queryFn: ({ signal }) => listReleaseVersions(workspaceId, signal),
    enabled: workspaceId !== "",
  });
  // Idle warmup for the queries a user is most likely to open next: the
  // drawer data of the first visible cards. Opt-in via prefetch settings.
  const idleWarmupJobs: IdleWarmupJob[] = useMemo(() => {
    const cards = snapshotQuery.data?.columns.flatMap((column) => column.cards) ?? [];
    return cards.slice(0, 2).flatMap((card) => [
      {
        queryKey: ["task", card.id],
        queryFn: ({ signal }) => getTask(card.id, signal),
      },
      {
        queryKey: ["task-transitions", card.id],
        queryFn: ({ signal }) => getTaskTransitions(card.id, signal),
      },
    ]);
  }, [snapshotQuery.data]);
  useIdleWarmup(queryClient, idleWarmupJobs);

  const taskTypesQuery = useQuery({
    queryKey: ["task-types"],
    queryFn: ({ signal }) => listTaskTypes(signal),
  });
  const milestonesQuery = useQuery({
    queryKey: ["milestones", workspaceId],
    queryFn: ({ signal }) => listMilestones(workspaceId, signal),
    enabled: workspaceId !== "",
  });
  const savedViews = useBoardSavedViews(boardId);

  // Column visibility/order is a per-board, per-user preference. It applies
  // to every board view (kanban, list, calendar, workload, swimlanes) and to
  // the card set the filters are built from, so a hidden column cannot leak
  // its values into filter options.
  const snapshotColumns = useMemo(() => snapshotQuery.data?.columns ?? [], [snapshotQuery.data]);
  const columnKeys = useMemo(() => snapshotColumns.map((column) => column.column.key), [snapshotColumns]);
  const columnPreferences = useColumnPreferences(boardId, identityId, activeViewId, columnKeys);
  const visibleSnapshotColumns = useMemo(
    () => visibleItems(snapshotColumns, (column) => column.column.key, columnPreferences.preferences),
    [snapshotColumns, columnPreferences.preferences],
  );

  const views = allowedViewModes(snapshotQuery.data?.definition);
  // `view` is the saved-view id in the board page; the presentation is separate.
  const persistedView = useMemo(
    () => readPresentation(boardId, identityId),
    [boardId, identityId],
  );
  const activeView = resolveViewMode(
    searchParams.get("presentation") ?? persistedView,
    snapshotQuery.data?.definition,
  );
  const changeView = (view: BoardViewMode) => {
    writePresentation(boardId, identityId, view);
    const next = new URLSearchParams(searchParams);
    next.set("presentation", view);
    setSearchParams(next, { replace: true });
  };

  useEffect(() => {
    // "all" matches every tenant event so transitions done elsewhere still
    // refresh this board; the handler filters by event type. Bursts of task
    // events are coalesced into one snapshot invalidation so a single change
    // does not refetch (and re-render the board) once per event.
    wsClient.subscribe(["board", "task", "all"], boardId ? [boardId] : []);
    let flushTimer: ReturnType<typeof setTimeout> | undefined;
    const off = wsClient.onEvent((event: DomainEvent) => {
      // A moved node can change who may see the board and its cards.
      if (!event.type.startsWith("task.") && event.type !== "hierarchy.node.moved") return;
      if (flushTimer !== undefined) clearTimeout(flushTimer);
      flushTimer = setTimeout(() => {
        flushTimer = undefined;
        // Detach any in-flight snapshot request first: it may have started
        // before this update and must not be reused or cache a stale ETag.
        invalidateBoardSnapshot(boardId);
        void queryClient.invalidateQueries({ queryKey: snapshotKey(boardId) });
      }, 200);
    });
    return () => {
      off();
      if (flushTimer !== undefined) clearTimeout(flushTimer);
    };
  }, [boardId, queryClient]);

  // Presentation state (calendar month/week, anchor day) lives beside the
  // saved-view and filter params, so keep it when those rewrites happen.
  const withPresentationParams = (base: URLSearchParams): URLSearchParams => {
    for (const key of ["presentation", "span", "date", "task"] as const) {
      const value = searchParams.get(key);
      if (value) base.set(key, value);
    }
    // The dependency graph owns its filter keys; a board-filter rewrite must
    // not drop them.
    for (const key of GRAPH_FILTER_PARAM_KEYS) {
      const value = searchParams.get(key);
      if (value) base.set(key, value);
    }
    for (const key of GRAPH_SNAPSHOT_PARAM_KEYS) {
      const value = searchParams.get(key);
      if (value) base.set(key, value);
    }
    return base;
  };

  // The open card is part of the URL so a board link can restore it and the
  // browser's back button closes it.
  const openDrawer = useCallback(
    (taskId: string) => {
      setDrawerTaskId(taskId);
      setSearchParams(withDrawerTask(searchParams, taskId), { replace: true });
    },
    [searchParams, setSearchParams],
  );
  const closeDrawer = useCallback(() => {
    setDrawerTaskId(null);
    setSearchParams(withDrawerTask(searchParams, null), { replace: true });
  }, [searchParams, setSearchParams]);
  useEffect(() => {
    const fromUrl = drawerTaskFromParams(searchParams);
    setDrawerTaskId((current) => (current === fromUrl ? current : fromUrl));
  }, [searchParams]);

  const writeUrl = (nextFilters: BoardFilters, viewId: string | null) => {
    setSearchParams(withPresentationParams(filtersToSearchParams(nextFilters, viewId)), {
      replace: true,
    });
  };

  // Board switches and browser back/forward re-read the URL state.
  const previousBoardRef = useRef(boardId);
  const defaultAppliedRef = useRef(false);
  const urlViewAppliedRef = useRef<string | null>(null);
  useEffect(() => {
    if (previousBoardRef.current === boardId) return;
    previousBoardRef.current = boardId;
    setFilters(filtersFromSearchParams(searchParams));
    setActiveViewId(searchParams.get("view"));
    setDefaultViewId(readDefaultView(boardId, identityId));
    defaultAppliedRef.current = false;
    urlViewAppliedRef.current = null;
  }, [boardId, identityId, searchParams]);

  // A view id in the URL applies its filters when the URL has none of its own.
  useEffect(() => {
    const viewParam = searchParams.get("view");
    if (!viewParam || savedViews.isLoading || urlViewAppliedRef.current === viewParam) return;
    urlViewAppliedRef.current = viewParam;
    const view = savedViews.views.find((item) => item.id === viewParam);
    if (view && !hasFilterParams(searchParams)) setFilters(view.filters);
  }, [savedViews.views, savedViews.isLoading, searchParams]);

  // The per-board default view only applies when the URL carries no state.
  useEffect(() => {
    if (defaultAppliedRef.current) return;
    if (searchParams.get("view") || hasFilterParams(searchParams)) {
      defaultAppliedRef.current = true;
      return;
    }
    if (!defaultViewId) {
      defaultAppliedRef.current = true;
      return;
    }
    if (savedViews.isLoading) return;
    const view = savedViews.views.find((item) => item.id === defaultViewId);
    if (!view) return;
    defaultAppliedRef.current = true;
    setActiveViewId(view.id);
    setFilters(view.filters);
  }, [defaultViewId, savedViews.views, savedViews.isLoading, searchParams]);

  // Drop a stale selection when a view is deleted or refreshed away.
  useEffect(() => {
    if (savedViews.isLoading) return;
    if (activeViewId && !savedViews.views.some((view) => view.id === activeViewId)) setActiveViewId(null);
  }, [savedViews.views, savedViews.isLoading, activeViewId]);

  // Forget a default that no longer exists once the account list has loaded.
  useEffect(() => {
    if (savedViews.isLoading || savedViews.source !== "api" || savedViews.isError) return;
    if (defaultViewId && !savedViews.views.some((view) => view.id === defaultViewId)) {
      setDefaultViewId(null);
      writeDefaultView(boardId, identityId, null);
    }
  }, [savedViews.views, savedViews.isLoading, savedViews.source, savedViews.isError, defaultViewId, boardId, identityId]);

  const transitionMutation = useMoveCard({
    boardId,
    onMoved: (input) => {
      setMoveMenu(null);
      announce(`Moved #${input.cardNumber} to ${input.targetLabel}.`);
      focusCard(input.taskId);
    },
    onFailed: (message, input) => {
      setMoveMenu(null);
      showToast("error", message);
      focusCard(input.taskId);
    },
  });

  // Cancellation removes the card from active work, so the board snapshot is
  // updated optimistically and rolled back if the server rejects the call.
  const cancelMutation = useOfflineMutation({
    mutationFn: (input: { taskId: string; reason: string }) => cancelTask(input.taskId, input.reason),
    onMutate: async (input) => {
      await queryClient.cancelQueries({ queryKey: snapshotKey(boardId) });
      const previous = queryClient.getQueriesData<BoardSnapshot>({ queryKey: snapshotKey(boardId) });
      // The snapshot keeps cancelled cards (include_cancelled), so mark the
      // card in place instead of removing it: the cancelled filter decides
      // whether it stays visible.
      const patch = { cancelled_at: new Date().toISOString(), cancel_reason: input.reason };
      updateSnapshots(queryClient, boardId, (snapshot) => patchCardInSnapshot(snapshot, input.taskId, patch));
      return { previous };
    },
    onError: (error, input, context) => {
      for (const [key, snapshot] of context?.previous ?? []) queryClient.setQueryData(key, snapshot);
      const reason = error instanceof ApiError ? error.message : "Could not cancel the card";
      showToast("error", reason);
      focusCard(input.taskId);
    },
    onSuccess: (task) => {
      setCancelCard(null);
      showToast("success", `Card #${task.number} cancelled`);
    },
    onSettled: () => {
      void queryClient.invalidateQueries({ queryKey: snapshotKey(boardId) });
      void queryClient.invalidateQueries({ queryKey: ["tasks"] });
      void queryClient.invalidateQueries({ queryKey: ["task"] });
    },
  });

  const cancelError =
    cancelMutation.error instanceof ApiError
      ? cancelMutation.error.message
      : cancelMutation.error
        ? "Could not cancel the card"
        : null;

  const rescheduleMutation = useRescheduleCard({
    boardId,
    onMoved: announce,
    onFailed: (message) => showToast("error", message),
  });
  const quickEdit = useQuickEditCard({
    boardId,
    onSaved: announce,
    onFailed: (message) => showToast("error", message),
  });
  const handleQuickEdit = useEvent((card: CardData, patch: QuickEditPatch) =>
    quickEdit.edit.mutate({ card, patch }),
  );
  const typeOptions = useMemo(() => {
    const allowed = snapshotQuery.data?.definition.task_types;
    const all = taskTypesQuery.data ?? [];
    const selected = allowed && allowed.length > 0 ? all.filter((type) => allowed.includes(type.key)) : all;
    const options = selected.map((type) => ({ key: type.key, name: type.name }));
    // Keep saved-view selections visible even when the type is no longer allowed.
    const known = new Set(options.map((option) => option.key));
    for (const key of filters.typeKeys) if (!known.has(key)) options.push({ key, name: key });
    return options;
  }, [snapshotQuery.data, taskTypesQuery.data, filters.typeKeys]);

  // A truncated board holds its newest cards only, so the server answers its
  // filters; until it has, the loaded cards that match are shown.
  const filterSearch = useBoardFilterSearch(boardId, filters, snapshotQuery.data?.truncated === true);
  const foundColumns = useMemo(
    () =>
      filterSearch.answer &&
      visibleItems(filterSearch.answer.columns, (column) => column.column.key, columnPreferences.preferences),
    [filterSearch.answer, columnPreferences.preferences],
  );

  const allCards = useMemo(
    () => visibleSnapshotColumns.flatMap((column) => column.cards),
    [visibleSnapshotColumns],
  );

  // Only the identities this board actually mentions are fetched. The full
  // directory is searched on demand by the assignee picker instead.
  const assigneeIds = useMemo(() => {
    const ids = new Set<string>();
    for (const card of allCards) for (const id of card.assignee_ids ?? []) ids.add(id);
    for (const column of foundColumns ?? [])
      for (const card of column.cards) for (const id of card.assignee_ids ?? []) ids.add(id);
    for (const id of filters.assigneeIds) if (id !== UNASSIGNED) ids.add(id);
    return Array.from(ids).sort();
  }, [allCards, foundColumns, filters.assigneeIds]);

  const identitiesQuery = useQuery({
    queryKey: ["identities-by-ids", assigneeIds],
    queryFn: ({ signal }) => listIdentitiesByIds(assigneeIds, signal),
    enabled: assigneeIds.length > 0,
    staleTime: 5 * 60_000,
    // One more assignee must not turn every known name into an id meanwhile.
    placeholderData: (previous) => previous,
  });
  const nameById = useMemo(() => {
    const names = new Map<string, string>();
    for (const identity of identitiesQuery.data ?? []) {
      names.set(identity.id, identity.display_name || identity.username || identity.id);
    }
    return names;
  }, [identitiesQuery.data]);

  const assigneeName = useEvent((id: string) => nameById.get(id) ?? id);

  const priorityOptions = useMemo(() => {
    const values = new Set<string>(PRIORITIES);
    for (const card of allCards) if (card.priority) values.add(card.priority.toLowerCase());
    for (const priority of filters.priorities) values.add(priority);
    return Array.from(values);
  }, [allCards, filters.priorities]);

  const assigneeOptions = useMemo(() => {
    const ids = new Set<string>();
    for (const card of allCards) for (const id of card.assignee_ids ?? []) ids.add(id);
    for (const id of filters.assigneeIds) if (id !== UNASSIGNED) ids.add(id);
    return Array.from(ids)
      .map((id) => ({ id, name: nameById.get(id) ?? id }))
      .sort((a, b) => a.name.localeCompare(b.name));
  }, [allCards, nameById, filters.assigneeIds]);

  const tagOptions = useMemo(() => {
    const tags = new Set<string>(allCards.flatMap((card) => card.tags ?? []));
    for (const tag of filters.tags) tags.add(tag);
    return Array.from(tags).sort();
  }, [allCards, filters.tags]);

  // Text filtering is the expensive part on a big board: keep the input
  // immediate but apply the text after a short settle.
  const deferredText = useDebouncedValue(filters.text, 150);
  const {
    typeKeys: filterTypeKeys,
    priorities: filterPriorities,
    assigneeIds: filterAssigneeIds,
    componentIds: filterComponentIds,
    fixVersionIds: filterFixVersionIds,
    tags: filterTags,
    cancelled: filterCancelled,
    milestoneIds: filterMilestoneIds,
  } = filters;
  const filteringFilters = useMemo(
    () => ({
      text: deferredText,
      typeKeys: filterTypeKeys,
      priorities: filterPriorities,
      assigneeIds: filterAssigneeIds,
      componentIds: filterComponentIds,
      fixVersionIds: filterFixVersionIds,
      tags: filterTags,
      cancelled: filterCancelled,
      milestoneIds: filterMilestoneIds,
    }),
    [deferredText, filterTypeKeys, filterPriorities, filterAssigneeIds, filterComponentIds, filterFixVersionIds, filterTags, filterCancelled, filterMilestoneIds],
  );

  const filteredColumns = useMemo(() => {
    if (foundColumns) return foundColumns;
    const nameOf = (id: string) => nameById.get(id) ?? id;
    return visibleSnapshotColumns.map((column) => {
      const cards = column.cards.filter((card) =>
        matchesFilters(card, filteringFilters, { assigneeName: nameOf }),
      );
      // Reuse the snapshot object when nothing was filtered out so memoized
      // columns and cards keep their identity across unrelated updates.
      return cards.length === column.cards.length ? column : { ...column, cards };
    });
  }, [foundColumns, visibleSnapshotColumns, filteringFilters, nameById]);

  const visibleCount = filteredColumns.reduce((sum, column) => sum + column.cards.length, 0);
  const totalCount = snapshotQuery.data?.total ?? 0;
  const allFilteredCards = useMemo(
    () => filteredColumns.flatMap((column) => column.cards),
    [filteredColumns],
  );
  const filtersActive = countActiveFilters(filters) > 0;

  // Filters can hide selected cards; drop those so the bulk bar only ever
  // acts on what the user can see.
  useEffect(() => {
    const visible = new Set(allFilteredCards.map((card) => card.id));
    setSelectedCardIds((current) => {
      const next = new Set([...current].filter((id) => visible.has(id)));
      return next.size === current.size ? current : next;
    });
  }, [allFilteredCards]);

  const bulkStateOptions = useMemo(() => {
    const options = new Map<string, string>();
    for (const column of snapshotQuery.data?.columns ?? []) {
      for (const state of column.column.state_keys) {
        if (!options.has(state)) options.set(state, column.column.label);
      }
    }
    return Array.from(options, ([key, label]) => ({ key, label }));
  }, [snapshotQuery.data]);

  const columnLabelByState = (state: string) =>
    visibleSnapshotColumns.find((column) => column.column.state_keys.includes(state))?.column.label;

  const loadTransitions = (taskId: string) =>
    queryClient.fetchQuery({
      queryKey: ["task-transitions", taskId],
      queryFn: () => getTaskTransitions(taskId, routeAbortRef.current?.signal),
      staleTime: 10_000,
    });

  const requestMoveToColumn = async (card: CardData, column: ColumnWithCards) => {
    let transitions: WorkflowTransition[];
    try {
      transitions = await loadTransitions(card.id);
    } catch (error) {
      if (isAbortError(error)) return;
      const message = error instanceof ApiError ? error.message : "Could not load workflow transitions";
      showToast("error", message);
      return;
    }
    // Reopening needs a note, so it is driven from the task drawer instead of
    // the drag/keyboard move paths.
    const candidates = transitions.filter(
      (transition) => transition.key !== "reopen" && column.column.state_keys.includes(transition.to),
    );
    if (candidates.length === 0) {
      showToast("info", `No workflow move from ${card.state_key} to ${column.column.label}.`);
      return;
    }
    if (candidates.length === 1) {
      transitionMutation.mutate({
        taskId: card.id,
        cardNumber: card.number,
        transitionKey: candidates[0].key,
        toState: candidates[0].to,
        targetLabel: column.column.label,
      });
      return;
    }
    setMoveMenu({ card, options: candidates });
  };

  const handleKeyboardMove = useEvent(async (card: CardData, direction: KeyboardMoveDirection) => {
    let transitions: WorkflowTransition[];
    try {
      transitions = await loadTransitions(card.id);
    } catch (error) {
      const message = error instanceof ApiError ? error.message : "Could not load workflow transitions";
      showToast("error", message);
      return;
    }
    const columns = snapshotQuery.data?.columns ?? [];
    const boardStates = new Set(columns.flatMap((column) => column.column.state_keys));
    // Only offer moves that land in a board column and do not need a note;
    // reopening is handled by the task drawer.
    const boardTransitions = transitions.filter(
      (transition) => transition.key !== "reopen" && boardStates.has(transition.to),
    );
    if (boardTransitions.length === 0) {
      showToast("info", `No workflow moves available on this board for #${card.number}.`);
      return;
    }
    if (direction === "menu") {
      setMoveMenu({ card, options: boardTransitions });
      return;
    }

    const currentIndex = columns.findIndex((column) => column.column.state_keys.includes(card.state_key));
    if (currentIndex === -1) {
      setMoveMenu({ card, options: boardTransitions });
      return;
    }
    const step = direction === "next" ? 1 : -1;
    for (let offset = 1; offset <= columns.length; offset += 1) {
      const index = (((currentIndex + step * offset) % columns.length) + columns.length) % columns.length;
      if (index === currentIndex) continue;
      const column = columns[index];
      const candidates = boardTransitions.filter((transition) => column.column.state_keys.includes(transition.to));
      if (candidates.length === 1) {
        transitionMutation.mutate({
          taskId: card.id,
          cardNumber: card.number,
          transitionKey: candidates[0].key,
          toState: candidates[0].to,
          targetLabel: column.column.label,
        });
        return;
      }
      if (candidates.length > 1) {
        setMoveMenu({ card, options: candidates });
        return;
      }
    }
    showToast("info", `No adjacent column can receive #${card.number}.`);
  });

  const handleDragStart = useCallback((event: DragEvent<HTMLDivElement>, cardId: string) => {
    setDraggingCardId(cardId);
    event.dataTransfer.setData("text/plain", cardId);
    event.dataTransfer.effectAllowed = "move";
  }, []);

  const handleDragEnd = useCallback(() => {
    setDraggingCardId(null);
    setDragOverColumn(null);
  }, []);

  const handleDragOverColumn = useEvent((event: DragEvent<HTMLElement>, column: ColumnWithCards) => {
    if (!draggingCardId) return;
    event.preventDefault();
    event.dataTransfer.dropEffect = "move";
    if (dragOverColumn !== column.column.key) setDragOverColumn(column.column.key);
  });

  const handleDragLeaveColumn = useCallback((event: DragEvent<HTMLElement>) => {
    const related = event.relatedTarget as Node | null;
    if (related && event.currentTarget.contains(related)) return;
    setDragOverColumn(null);
  }, []);

  const handleDrop = useEvent((column: ColumnWithCards) => {
    const cardId = draggingCardId;
    setDraggingCardId(null);
    setDragOverColumn(null);
    if (!cardId) return;
    const card = allFilteredCards.find((item) => item.id === cardId);
    if (!card) return;
    if (column.column.state_keys.includes(card.state_key)) return;
    void requestMoveToColumn(card, column);
  });

  const handleCardOpen = useEvent((cardId: string, event?: ReactMouseEvent<HTMLDivElement>) => {
    if (!event || (!event.shiftKey && !event.ctrlKey && !event.metaKey)) {
      openDrawer(cardId);
      return;
    }
    event.preventDefault();
    if (event.shiftKey) {
      const ordered = allFilteredCards.map((card) => card.id);
      setSelectedCardIds((current) => selectRange(ordered, current, selectionAnchor.current, cardId));
      return;
    }
    selectionAnchor.current = cardId;
    setSelectedCardIds((current) => toggleSelection(current, cardId));
  });

  const handleToggleColumn = useEvent((column: ColumnWithCards) => {
    setSelectedCardIds((current) => toggleAllSelection(current, column.cards.map((card) => card.id)));
  });

  const clearSelection = useCallback(() => {
    setSelectedCardIds(new Set());
    setBulkOutcomes([]);
    selectionAnchor.current = null;
  }, []);

  const redoMutation = useMutation({
    mutationFn: (steps: BulkUndoStep[]) =>
      runBulkRedo(steps, {
        getTask: (taskId) => getTask(taskId),
        transitions: (taskId) => loadTransitions(taskId),
        transition: (taskId, key) => transitionTask(taskId, key),
        update: (taskId, input, version) => updateTask(taskId, input, version),
        archive: (taskId) => archiveTask(taskId),
        cancel: (taskId, reason) => cancelTask(taskId, reason),
      }),
    onSuccess: (outcomes) => {
      setRedoOutcomes(outcomes);
      const failed = outcomes.filter((outcome) => !outcome.ok).length;
      showToast(
        failed === 0 ? "success" : "error",
        `Redo: ${formatNumber(outcomes.length - failed)} reapplied${failed ? ` · ${formatNumber(failed)} failed` : ""}`,
      );
      void queryClient.invalidateQueries({ queryKey: snapshotKey(boardId) });
      void queryClient.invalidateQueries({ queryKey: ["tasks"] });
      void queryClient.invalidateQueries({ queryKey: ["task"] });
      void queryClient.invalidateQueries({ queryKey: ["task-transitions"] });
    },
    onError: (error) => {
      showToast("error", error instanceof ApiError ? error.message : "Redo failed");
    },
  });
  const redoWindow = useRedoWindow<BulkUndoStep[]>((steps) => redoMutation.mutate(steps));

  const undoMutation = useMutation({
    mutationFn: (steps: BulkUndoStep[]) =>
      runBulkUndo(steps, {
        transitions: (taskId) => loadTransitions(taskId),
        transition: (taskId, key) => transitionTask(taskId, key),
        update: (taskId, input, version) => updateTask(taskId, input, version),
        restore: (taskId) => restoreTask(taskId),
      }),
    onSuccess: (outcomes, steps) => {
      setUndoOutcomes(outcomes);
      const failed = outcomes.filter((outcome) => !outcome.ok).length;
      const succeeded = outcomes.length - failed;
      showToast(
        failed === 0 ? "success" : "error",
        `Undo: ${formatNumber(succeeded)} restored${failed ? ` · ${formatNumber(failed)} failed` : ""}`,
      );
      const restored = new Set(outcomes.filter((outcome) => outcome.ok).map((outcome) => outcome.cardId));
      const redoable = steps.filter((step) => restored.has(step.cardId));
      setRedoOutcomes([]);
      if (redoable.length > 0) redoWindow.offerRedo(redoable);
      else redoWindow.dismiss();
      void queryClient.invalidateQueries({ queryKey: snapshotKey(boardId) });
      void queryClient.invalidateQueries({ queryKey: ["tasks"] });
      void queryClient.invalidateQueries({ queryKey: ["task"] });
      void queryClient.invalidateQueries({ queryKey: ["task-transitions"] });
    },
    onError: (error) => {
      showToast("error", error instanceof ApiError ? error.message : "Undo failed");
    },
  });
  const {
    offer: undoOffer,
    outcomes: undoOutcomes,
    setOutcomes: setUndoOutcomes,
    offerUndo,
    undo: requestUndo,
    dismiss: dismissUndo,
  } = useBulkUndo((steps) => undoMutation.mutate(steps));
  const dismissBulkUndo = useCallback(() => {
    dismissUndo();
    redoWindow.dismiss();
    setRedoOutcomes([]);
  }, [dismissUndo, redoWindow]);

  // Feed the history panel from the reversible offers and their results.
  useEffect(() => {
    if (!undoOffer) return;
    pushHistory(
      "bulk",
      `Bulk action · ${formatNumber(undoOffer.steps.length)} card${undoOffer.steps.length === 1 ? "" : "s"}`,
      undoOffer.steps.map((step) => ({ id: step.cardId, number: step.number, title: step.title })),
    );
  }, [undoOffer, pushHistory]);
  useEffect(() => {
    const offer = quickEdit.undoOffer;
    if (!offer) return;
    pushHistory("inline", `Inline edit #${offer.number}: ${offer.fields.join(", ")}`, [
      { id: offer.cardId, number: offer.number, title: `#${offer.number}` },
    ]);
  }, [quickEdit.undoOffer, pushHistory]);
  useEffect(() => {
    if (undoOutcomes.length > 0) recordHistoryConflicts("bulk", undoOutcomes.filter((outcome) => !outcome.ok).length);
  }, [undoOutcomes, recordHistoryConflicts]);
  useEffect(() => {
    if (redoOutcomes.length > 0) recordHistoryConflicts("bulk", redoOutcomes.filter((outcome) => !outcome.ok).length);
  }, [redoOutcomes, recordHistoryConflicts]);
  useEffect(() => {
    if (quickEdit.undoOutcome) recordHistoryConflicts("inline", quickEdit.undoOutcome.conflicts.length);
  }, [quickEdit.undoOutcome, recordHistoryConflicts]);
  useEffect(() => {
    if (quickEdit.redoOutcome) recordHistoryConflicts("inline", quickEdit.redoOutcome.conflicts.length);
  }, [quickEdit.redoOutcome, recordHistoryConflicts]);

  const undoLast = useEvent(() => {
    if (undoOffer) requestUndo();
    else if (quickEdit.undoOffer) quickEdit.undo();
  });
  const redoLast = useEvent(() => {
    if (redoWindow.offer) redoWindow.redo();
    else if (quickEdit.redoOffer) quickEdit.redo();
  });
  useHistoryShortcuts({ onUndo: undoLast, onRedo: redoLast });

  const archiveNotGranted = useRolesLack("archive", workspaceId, boardId);
  const bulkMutation = useMutation({
    mutationFn: (action: BulkAction) => {
      const cards = allFilteredCards.filter((card) => selectedCardIds.has(card.id));
      return runBulkAction(cards, action, {
        transitions: (taskId) => loadTransitions(taskId),
        transition: (taskId, key) => transitionTask(taskId, key),
        update: (taskId, input, version) => updateTask(taskId, input, version),
        archive: (taskId) => archiveTask(taskId),
        cancel: (taskId, reason) => cancelTask(taskId, reason),
      });
    },
    onSuccess: (outcomes) => {
      setBulkOutcomes(outcomes);
      const failed = outcomes.filter((outcome) => !outcome.ok).map((outcome) => outcome.cardId);
      setSelectedCardIds(new Set(failed));
      const succeeded = outcomes.length - failed.length;
      showToast(
        failed.length === 0 ? "success" : "error",
        `${formatNumber(succeeded)} of ${formatNumber(outcomes.length)} cards updated${failed.length ? ` · ${formatNumber(failed.length)} failed` : ""}`,
      );
      // Only the cards that actually succeeded get an undo step.
      const undoCards = outcomes.flatMap((outcome) => (outcome.undo ? [outcome.undo] : []));
      setUndoOutcomes([]);
      setRedoOutcomes([]);
      redoWindow.dismiss();
      offerUndo(undoCards);
      void queryClient.invalidateQueries({ queryKey: snapshotKey(boardId) });
      void queryClient.invalidateQueries({ queryKey: ["tasks"] });
      void queryClient.invalidateQueries({ queryKey: ["task"] });
      void queryClient.invalidateQueries({ queryKey: ["task-transitions"] });
    },
    onError: (error) => {
      showToast("error", error instanceof ApiError ? error.message : "Bulk action failed");
    },
  });

  const handleCloseDrawer = useCallback(() => closeDrawer(), [closeDrawer]);
  const handleCancelCard = useCallback((card: CardData) => setCancelCard(card), []);
  const cardKey = useCallback((card: CardData) => card.id, []);
  const handleIntentPrefetch = useCallback(
    (cardId: string) => {
      void queryClient.prefetchQuery({
        queryKey: ["task", cardId],
        queryFn: ({ signal }) => getTask(cardId, signal),
      });
    },
    [queryClient],
  );

  const renderCard = useCallback(
    (card: CardData) => (
      <BoardCard
        card={card}
        nameById={nameById}
        dragging={draggingCardId === card.id}
        selected={selectedCardIds.has(card.id)}
        onOpen={handleCardOpen}
        onDragStart={handleDragStart}
        onDragEnd={handleDragEnd}
        onKeyboardMove={handleKeyboardMove}
        onCancel={handleCancelCard}
        onAssign={setAssignCard}
        onQuickEdit={handleQuickEdit}
        onIntentPrefetch={handleIntentPrefetch}
        agingThresholds={agingThresholds}
      />
    ),
    [nameById, draggingCardId, selectedCardIds, handleCardOpen, handleDragStart, handleDragEnd, handleKeyboardMove, handleCancelCard, handleQuickEdit, handleIntentPrefetch, agingThresholds],
  );

  const changeFilters = (next: BoardFilters) => {
    setFilters(next);
    setActiveViewId(null);
    writeUrl(next, null);
  };

  const handleApplyView = (view: BoardViewOption) => {
    if (activeViewId === view.id) {
      // Clicking the applied view again detaches it but keeps the filters.
      setActiveViewId(null);
      writeUrl(filters, null);
      return;
    }
    setActiveViewId(view.id);
    setFilters(view.filters);
    writeUrl(view.filters, view.id);
  };

  const handleSaveView = async (name: string, viewFilters: BoardFilters): Promise<boolean> => {
    try {
      await savedViews.save(name, viewFilters);
      showToast("success", `View "${name}" saved.`);
      return true;
    } catch (error) {
      showToast("error", error instanceof ApiError ? error.message : "Could not save view");
      return false;
    }
  };

  const handleRenameView = async (viewId: string, name: string): Promise<boolean> => {
    try {
      await savedViews.rename(viewId, name);
      showToast("success", `View renamed to "${name}".`);
      return true;
    } catch (error) {
      showToast("error", error instanceof ApiError ? error.message : "Could not rename view");
      return false;
    }
  };

  const handleDeleteView = async (viewId: string): Promise<boolean> => {
    const view = savedViews.views.find((item) => item.id === viewId);
    try {
      await savedViews.remove(viewId);
      if (activeViewId === viewId) {
        setActiveViewId(null);
        writeUrl(filters, null);
      }
      if (defaultViewId === viewId) {
        setDefaultViewId(null);
        writeDefaultView(boardId, identityId, null);
      }
      showToast("success", `View "${view?.name ?? "view"}" deleted.`);
      return true;
    } catch (error) {
      showToast("error", error instanceof ApiError ? error.message : "Could not delete view");
      return false;
    }
  };

  const handleSetSharing = async (viewId: string, sharing: string): Promise<boolean> => {
    try {
      await savedViews.setSharing(viewId, sharing);
      showToast("success", sharing === "private" ? "View is private again." : "View shared with the workspace.");
      return true;
    } catch (error) {
      showToast("error", error instanceof ApiError ? error.message : "Could not update sharing");
      return false;
    }
  };

  const handleSetDefault = (viewId: string | null) => {
    setDefaultViewId(viewId);
    writeDefaultView(boardId, identityId, viewId);
    const view = savedViews.views.find((item) => item.id === viewId);
    showToast(
      "success",
      viewId ? `"${view?.name ?? "View"}" opens by default on this board.` : "Default view cleared.",
    );
  };

  const handleCopyLink = async (): Promise<boolean> => {
    const url = new URL(window.location.href);
    url.search = withPresentationParams(filtersToSearchParams(filters, activeViewId)).toString();
    const copied = await copyText(url.toString());
    showToast(copied ? "success" : "error", copied ? "Link copied to clipboard." : "Could not copy the link.");
    return copied;
  };

  const closeMoveMenu = () => {
    const cardId = moveMenu?.card.id;
    setMoveMenu(null);
    if (cardId) focusCard(cardId);
  };

  const handleChooseMove = (transition: WorkflowTransition) => {
    if (!moveMenu) return;
    transitionMutation.mutate({
      taskId: moveMenu.card.id,
      cardNumber: moveMenu.card.number,
      transitionKey: transition.key,
      toState: transition.to,
      targetLabel: columnLabelByState(transition.to) ?? transition.to,
    });
  };

  return (
    <div
      className="flex h-full flex-col"
      aria-busy={transitionMutation.isPending || cancelMutation.isPending || rescheduleMutation.isPending}
    >
      {activeView === "kanban" ? (
        <p id="board-card-help" className="sr-only">
          Press {BOARD_CARD_HELP}
        </p>
      ) : null}
      <BoardToolbar
        title={snapshotQuery.data?.definition.name ?? terms.board}
        createLabel={`New ${terms.task}`}
        onCreateTask={() => setCreateOpen(true)}
        filters={filters}
        onChangeFilters={changeFilters}
        typeOptions={typeOptions}
        milestoneOptions={(milestonesQuery.data ?? []).map((milestone) => ({ id: milestone.id, name: milestone.name }))}
        priorityOptions={priorityOptions}
        assigneeOptions={assigneeOptions}
        componentOptions={(componentsQuery.data ?? []).map((component) => ({ id: component.id, name: component.name }))}
        fixVersionOptions={(releaseVersionsQuery.data ?? []).map((version) => ({ id: version.id, name: version.name }))}
        tagOptions={tagOptions}
        panelOpen={filterPanelOpen}
        onTogglePanel={() => setFilterPanelOpen((open) => !open)}
        viewsMenu={
          <>
            {snapshotColumns.length > 0 ? (
              <ColumnPreferencesMenu
                columns={snapshotColumns.map((column) => ({
                  key: column.column.key,
                  label: column.column.label,
                }))}
                controller={columnPreferences}
                activeViewName={savedViews.views.find((view) => view.id === activeViewId)?.name ?? null}
              />
            ) : null}
            <SavedViewsMenu
              controller={savedViews}
              onIntentPrefetch={() => {
                void queryClient.prefetchQuery({
                  queryKey: viewsKey(boardId),
                  queryFn: ({ signal }) => listViews(boardId, signal),
                });
              }}
              filters={filters}
              activeViewId={activeViewId}
              defaultViewId={defaultViewId}
              onApply={handleApplyView}
              onSetDefault={handleSetDefault}
              onSave={handleSaveView}
              onRename={handleRenameView}
              onDelete={handleDeleteView}
              onSetSharing={handleSetSharing}
              onCopyLink={handleCopyLink}
            />
          </>
        }
        presetsBar={
          <FilterPresets
            views={savedViews.views}

            activeViewId={activeViewId}
            onApply={handleApplyView}
            onRemove={(view) => void handleDeleteView(view.id)}
          />
        }
        views={views}
        activeView={activeView}
        onChangeView={changeView}
        swimlaneBy={swimlaneBy}
        onChangeSwimlane={changeSwimlane}
        swimlanesEnabled={swimlanesEnabled}
        agingWarnHours={agingThresholds.warnHours}
        onAgingWarnHoursChange={changeAgingWarn}
        wipWarnRatio={wipThresholds.warnRatio}
        onWipWarnRatioChange={changeWipWarn}
      />
      <TruncatedBoardNotice snapshot={snapshotQuery.data} search={filterSearch} />
      <HiddenTriageNotice count={snapshotQuery.data?.hidden_pending_triage} workspaceId={workspaceId} />

      {activeView === "kanban" ? (
        <BulkActionBar
          selectedCount={selectedCardIds.size}
          stateOptions={bulkStateOptions}
          pending={bulkMutation.isPending}
          outcomes={bulkOutcomes}
          onMove={(toState) => bulkMutation.mutate({ type: "move", toState })}
          onAssign={(assigneeIds) => bulkMutation.mutate({ type: "assign", assigneeIds })}
          onTag={(tag) => bulkMutation.mutate({ type: "tag", tag })}
          archiveNotGranted={archiveNotGranted}
          onArchive={() => bulkMutation.mutate({ type: "archive" })}
          onCancel={(reason) => bulkMutation.mutate({ type: "cancel", reason })}
          onClear={clearSelection}
        />
      ) : null}
      {activeView === "kanban" ? (
        <ActionHistoryPanel
          entries={historyEntries}
          onClear={clearHistory}
          onRemove={removeHistoryEntry}
          onOpenCard={(cardId) => openDrawer(cardId)}
        />
      ) : null}

      <CyclePanel
        boardId={boardId}
        cards={allCards}
        onChanged={() => {
          void snapshotQuery.refetch();
        }}
        openTaskId={drawerTaskId}
        onOpenCard={openDrawer}
      />

      <div className="sr-only" role="status" aria-live="polite" aria-atomic="true">
        {announcement}
      </div>

      {snapshotQuery.isLoading ? (
        <BoardSkeleton />
      ) : snapshotQuery.isError ? (
        <div className="flex flex-1 items-center justify-center p-6">
          <EmptyState
            title="Board unavailable"
            description={snapshotQuery.error instanceof ApiError ? snapshotQuery.error.message : "Failed to load board"}
          />
        </div>
      ) : snapshotColumns.length > 0 && visibleSnapshotColumns.length === 0 ? (
        <div className="flex flex-1 items-center justify-center p-6">
          <EmptyState
            title="All columns are hidden"
            description="Show a column from the Columns menu to see its cards again."
            action={
              <Button variant="secondary" onClick={columnPreferences.reset}>
                Reset columns
              </Button>
            }
          />
        </div>
      ) : filteredColumns.length === 0 ? (
        <div className="flex flex-1 items-center justify-center p-6">
          <EmptyState title="This board has no columns" description="Configure its columns in the Board Designer." />
        </div>
      ) : visibleCount === 0 && totalCount > 0 && !filtersActive && columnPreferences.preferences.hidden.length > 0 ? (
        <div className="flex flex-1 items-center justify-center p-6">
          <EmptyState
            title="No cards in the visible columns"
            description="The remaining cards are in hidden columns."
            action={
              <Button variant="secondary" onClick={columnPreferences.reset}>
                Reset columns
              </Button>
            }
          />
        </div>
      ) : visibleCount === 0 && (filterSearch.searching || filterSearch.error) ? (
        <div className="flex flex-1 items-center justify-center p-6">
          <EmptyState
            title={filterSearch.error ? "Older cards could not be searched" : "Searching older cards…"}
            description="None of the cards loaded so far match these filters."
          />
        </div>
      ) : visibleCount === 0 && totalCount > 0 ? (
        <div className="flex flex-1 items-center justify-center p-6">
          <EmptyState
            title="No cards match these filters"
            description="Adjust the filters or clear them to see every card on this board."
            action={
              <Button variant="secondary" onClick={() => changeFilters(emptyFilters())}>
                Clear filters
              </Button>
            }
          />
        </div>
      ) : activeView === "list" ? (
        <Suspense fallback={null}>
          <BoardListView
            columns={filteredColumns}
            assigneeNames={nameById}
            filtersActive={filtersActive}
            onOpenCard={(cardId) => openDrawer(cardId)}
            onClearFilters={() => changeFilters(emptyFilters())}
          />
        </Suspense>
      ) : activeView === "workload" ? (
        <Suspense fallback={<BoardViewFallback />}>
          <WorkloadView
            cards={allFilteredCards}
            assigneeName={assigneeName}
            filtersActive={filtersActive}
            onOpenCard={(cardId) => openDrawer(cardId)}
            onClearFilters={() => changeFilters(emptyFilters())}
          />
        </Suspense>
      ) : activeView === "graph" ? (
        <Suspense fallback={<BoardViewFallback />}>
          <DependencyGraphView
            cards={allFilteredCards}
            dependencies={snapshotQuery.data?.dependencies}
            onOpenCard={(cardId) => openDrawer(cardId)}
            filtersActive={filtersActive}
            onClearFilters={() => changeFilters(emptyFilters())}
            boardId={boardId}
            assigneeName={assigneeName}
            authorId={identityId}
            authorName={sessionIdentity?.display_name || sessionIdentity?.username || identityId}
          />
        </Suspense>
      ) : activeView === "calendar" ? (
        <Suspense fallback={null}>
          <CalendarView
            cards={allFilteredCards}
            assigneeNames={nameById}
            filtersActive={filtersActive}
            pendingCardId={rescheduleMutation.isPending ? (rescheduleMutation.variables?.card.id ?? null) : null}
            onOpenTask={(cardId) => openDrawer(cardId)}
            onReschedule={(card, dueDate) => rescheduleMutation.mutate({ card, dueDate })}
            onClearFilters={() => changeFilters(emptyFilters())}
          />
        </Suspense>
      ) : swimlanesEnabled && swimlaneBy !== "none" ? (
        <Suspense fallback={null}>
          <SwimlaneBoard
            columns={filteredColumns}
            group={swimlaneBy}
            boardId={boardId}
            viewId={swimlaneViewKey}
            assigneeName={assigneeName}
            selectedAssigneeIds={filters.assigneeIds}
            selectedPriorities={filters.priorities}
            selectedTypeKeys={filters.typeKeys}
            itemKey={cardKey}
            renderCard={renderCard}
            dragOverColumn={dragOverColumn}
            onDragOver={handleDragOverColumn}
            onDragLeave={handleDragLeaveColumn}
            onDrop={handleDrop}
            wipThresholds={wipThresholds}
          />
        </Suspense>
      ) : (
        <div className="min-h-0 flex-1">
          <div className="h-full overflow-x-auto p-4">
            <div className="flex h-full min-w-max gap-4 print:h-auto print:min-w-0 print:flex-wrap">
              {filteredColumns.map((column) => (
                <BoardColumn
                  key={column.column.key}
                  column={column}
                  selection={{
                    selected: column.cards.filter((card) => selectedCardIds.has(card.id)).length,
                    total: column.cards.length,
                    onToggleAll: () => handleToggleColumn(column),
                  }}
                  dragOver={dragOverColumn === column.column.key}
                  onDragOver={handleDragOverColumn}
                  onDragLeave={handleDragLeaveColumn}
                  onDrop={handleDrop}
                  wipThresholds={wipThresholds}
                  truncated={(filterSearch.answer ?? snapshotQuery.data)?.truncated}
                >
                  <VirtualizedCardList
                    items={column.cards}
                    itemKey={cardKey}
                    renderItem={renderCard}
                    label={`${column.column.label} cards`}
                    estimateSize={104}
                  />
                </BoardColumn>
              ))}
            </div>
          </div>
        </div>
      )}

      <CardMoveMenu
        card={moveMenu?.card ?? null}
        options={moveMenu?.options ?? []}
        columnLabel={columnLabelByState}
        pending={transitionMutation.isPending}
        onChoose={handleChooseMove}
        onClose={closeMoveMenu}
      />

      {assignCard ? (
        <AssignCardDialog card={assignCard} nameOf={assigneeName} onClose={() => setAssignCard(null)} />
      ) : null}

      <CancelTaskDialog
        open={cancelCard !== null}
        cardLabel={cancelCard ? `#${cancelCard.number} ${cancelCard.title}` : undefined}
        pending={cancelMutation.isPending}
        error={cancelError}
        onClose={() => {
          if (!cancelMutation.isPending) {
            setCancelCard(null);
            cancelMutation.reset();
          }
        }}
        onConfirm={(reason) => {
          if (cancelCard) cancelMutation.mutate({ taskId: cancelCard.id, reason });
        }}
      />

      <TaskDrawerMount taskId={drawerTaskId} onClose={handleCloseDrawer} />
      {createOpen ? (
        <Suspense fallback={null}>
          <CreateTaskDialog
            open
            onClose={() => setCreateOpen(false)}
            workspaceId={workspaceId}
            defaultBoardId={boardId}
            onCreated={setCreatedTask}
          />
        </Suspense>
      ) : null}

      {createdTask ? (
        <TaskCreatedToast
          key={createdTask.id}
          task={createdTask}
          workspaceId={workspaceId}
          onDismiss={() => setCreatedTask(null)}
        />
      ) : null}

      <BulkUndoToast
        offer={undoOffer}
        pending={undoMutation.isPending}
        outcomes={undoOutcomes}
        onUndo={requestUndo}
        onDismiss={dismissBulkUndo}
        redoOffer={redoWindow.offer}
        redoPending={redoMutation.isPending}
        redoOutcomes={redoOutcomes}
        onRedo={redoWindow.redo}
      />
      <InlineUndoToast
        offer={quickEdit.undoOffer}
        pending={quickEdit.undoPending}
        outcome={quickEdit.undoOutcome}
        onUndo={quickEdit.undo}
        onDismiss={quickEdit.dismissUndo}
        redoOffer={quickEdit.redoOffer}
        redoPending={quickEdit.redoPending}
        redoOutcome={quickEdit.redoOutcome}
        onRedo={quickEdit.redo}
      />
      {toast ? <Toast key={toast.id} message={toast.message} kind={toast.kind} onDismiss={dismissToast} /> : null}
    </div>
  );
}
