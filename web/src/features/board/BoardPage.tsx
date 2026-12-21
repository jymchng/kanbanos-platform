import { DragEvent, Suspense, lazy, useCallback, useEffect, useMemo, useRef, useState } from "react";
import { useParams, useSearchParams } from "react-router-dom";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import {
  ApiError,
  BoardSnapshot,
  Card as CardData,
  cancelTask,
  ColumnWithCards,
  getBoardSnapshot,
  getSessionIdentity,
  getTaskTransitions,
  listIdentities,
  listTaskTypes,
  transitionTask,
  updateTask,
  WorkflowTransition,
} from "@/lib/api";
import { DomainEvent, wsClient } from "@/lib/ws";
import { useEvent } from "@/lib/useEvent";
import { useTerminology } from "@/lib/terminology";
import { CancelTaskDialog } from "@/features/task/CancelTaskDialog";
import { CreateTaskDialog } from "@/features/board/CreateTaskDialog";
import { Button } from "@/components/ui/Button";
import { Drawer } from "@/components/ui/Drawer";
import { EmptyState } from "@/components/ui/EmptyState";
import { Skeleton, SkeletonText } from "@/components/ui/Skeleton";
import { Spinner } from "@/components/ui/Spinner";
import { Toast } from "@/components/ui/Toast";
import { BoardCard, KeyboardMoveDirection } from "./BoardCard";
import { BoardColumn } from "./BoardColumn";
import { BoardListView } from "./BoardListView";
import { BoardToolbar } from "./BoardToolbar";
import { CardMoveMenu } from "./CardMoveMenu";
import { VirtualizedCardList } from "./VirtualizedCardList";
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
import { BoardViewOption, useBoardSavedViews } from "./useBoardSavedViews";
import { SavedViewsMenu } from "./SavedViewsMenu";
import { allowedViewModes, resolveViewMode, BoardViewMode } from "./boardViews";
import { CalendarView } from "@/features/calendar/CalendarView";

const PRIORITIES = ["critical", "high", "medium", "low"];

// The task drawer is only needed once a card is opened, so its code (and the
// activity timeline it pulls in) lives in a separate chunk.
const TaskDrawer = lazy(() => import("@/features/task/TaskDrawer"));

const snapshotKey = (boardId: string) => ["board-snapshot", boardId];

const noop = () => {};

function DrawerLoading() {
  return (
    <Drawer open onClose={noop} title="Task">
      <div className="space-y-4">
        <Skeleton className="h-5 w-1/2" />
        <SkeletonText lines={2} />
        <Skeleton className="h-24 w-full" />
        <SkeletonText lines={4} />
      </div>
    </Drawer>
  );
}

function TaskDrawerLazy({ taskId, onClose }: { taskId: string | null; onClose: () => void }) {
  if (!taskId) return null;
  return (
    <Suspense fallback={<DrawerLoading />}>
      <TaskDrawer taskId={taskId} onClose={onClose} />
    </Suspense>
  );
}

/**
 * Moves a card to `toState` in a snapshot copy, keeping WIP counters coherent.
 * Used for the optimistic update; the transition API remains the source of
 * truth and the previous snapshot is restored if it rejects.
 */
function moveCardInSnapshot(snapshot: BoardSnapshot, cardId: string, toState: string): BoardSnapshot {
  const columns = snapshot.columns.map((column) => ({ ...column, cards: [...column.cards] }));
  const source = columns.find((column) => column.cards.some((card) => card.id === cardId));
  const moved = source?.cards.find((card) => card.id === cardId);
  if (!source || !moved || moved.state_key === toState) return snapshot;
  const target = columns.find((column) => column.column.state_keys.includes(toState));
  if (!target) return snapshot;

  source.cards = source.cards.filter((card) => card.id !== cardId);
  target.cards.push({ ...moved, state_key: toState });

  for (const column of new Set([source, target])) {
    column.wip_usage = column.cards.length;
    column.over_limit =
      column.wip_limit !== null && column.wip_limit !== undefined && column.cards.length > column.wip_limit;
  }
  return { ...snapshot, columns };
}

/**
 * Applies a due-date change to a snapshot copy for the optimistic update.
 * The task update endpoint stays the source of truth; the previous snapshot
 * is restored if it rejects.
 */
function rescheduleCardInSnapshot(
  snapshot: BoardSnapshot,
  cardId: string,
  dueDate: string | null,
): BoardSnapshot {
  return {
    ...snapshot,
    columns: snapshot.columns.map((column) => ({
      ...column,
      cards: column.cards.map((card) => (card.id === cardId ? { ...card, due_date: dueDate } : card)),
    })),
  };
}

interface MoveMenuState {
  card: CardData;
  options: WorkflowTransition[];
}

interface TransitionInput {
  taskId: string;
  cardNumber: number;
  transitionKey: string;
  toState: string;
  targetLabel: string;
}

/** Clipboard with a fallback for browsers without the async clipboard API. */
async function copyText(text: string): Promise<boolean> {
  try {
    if (navigator.clipboard?.writeText) {
      await navigator.clipboard.writeText(text);
      return true;
    }
  } catch {
    // fall through to the legacy path
  }
  try {
    const area = document.createElement("textarea");
    area.value = text;
    area.setAttribute("readonly", "");
    area.style.position = "fixed";
    area.style.opacity = "0";
    document.body.appendChild(area);
    area.select();
    const copied = document.execCommand("copy");
    area.remove();
    return copied;
  } catch {
    return false;
  }
}

interface RescheduleInput {
  card: CardData;
  dueDate: string | null;
}

export default function BoardPage() {
  const params = useParams();
  const workspaceId = params.workspaceId ?? "";
  const boardId = params.boardId ?? "";
  const queryClient = useQueryClient();
  const terms = useTerminology();
  const [searchParams, setSearchParams] = useSearchParams();
  const identityId = getSessionIdentity()?.id ?? "";

  const [filters, setFilters] = useState<BoardFilters>(() => filtersFromSearchParams(searchParams));
  const [filterPanelOpen, setFilterPanelOpen] = useState(false);
  const [activeViewId, setActiveViewId] = useState<string | null>(() => searchParams.get("view"));
  const [defaultViewId, setDefaultViewId] = useState<string | null>(() => readDefaultView(boardId, identityId));
  const [drawerTaskId, setDrawerTaskId] = useState<string | null>(null);
  const [draggingCardId, setDraggingCardId] = useState<string | null>(null);
  const [dragOverColumn, setDragOverColumn] = useState<string | null>(null);
  const [moveMenu, setMoveMenu] = useState<MoveMenuState | null>(null);
  const [cancelCard, setCancelCard] = useState<CardData | null>(null);
  const { toast, pushToast: showToast, dismissToast } = useToastQueue();
  const [announcement, setAnnouncement] = useState("");
  const [createOpen, setCreateOpen] = useState(false);

  const announce = useCallback((message: string) => setAnnouncement(message), []);
  const focusCard = useCallback((cardId: string) => {
    window.setTimeout(() => {
      document.querySelector<HTMLElement>(`[data-card-id="${cardId}"]`)?.focus();
    }, 0);
  }, []);

  const snapshotQuery = useQuery({
    queryKey: snapshotKey(boardId),
    queryFn: () => getBoardSnapshot(boardId),
    enabled: boardId !== "",
  });
  const taskTypesQuery = useQuery({ queryKey: ["task-types"], queryFn: listTaskTypes });
  const identitiesQuery = useQuery({ queryKey: ["identities"], queryFn: () => listIdentities({ limit: 500 }) });
  const savedViews = useBoardSavedViews(boardId);

  const views = allowedViewModes(snapshotQuery.data?.definition);
  // `view` is the saved-view id in the board page; the presentation is separate.
  const activeView = resolveViewMode(searchParams.get("presentation"), snapshotQuery.data?.definition);
  const changeView = (view: BoardViewMode) => {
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
      if (!event.type.startsWith("task.") && !event.type.startsWith("board.")) return;
      if (flushTimer !== undefined) clearTimeout(flushTimer);
      flushTimer = setTimeout(() => {
        flushTimer = undefined;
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
    for (const key of ["presentation", "span", "date"] as const) {
      const value = searchParams.get(key);
      if (value) base.set(key, value);
    }
    return base;
  };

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

  const transitionMutation = useMutation({
    mutationFn: (input: TransitionInput) => transitionTask(input.taskId, input.transitionKey),
    onMutate: async (input) => {
      await queryClient.cancelQueries({ queryKey: snapshotKey(boardId) });
      const previous = queryClient.getQueryData<BoardSnapshot>(snapshotKey(boardId));
      if (previous) {
        queryClient.setQueryData(snapshotKey(boardId), moveCardInSnapshot(previous, input.taskId, input.toState));
      }
      return { previous };
    },
    onSuccess: (_task, input) => {
      setMoveMenu(null);
      announce(`Moved #${input.cardNumber} to ${input.targetLabel}.`);
      focusCard(input.taskId);
    },
    onError: (error, input, context) => {
      if (context?.previous) queryClient.setQueryData(snapshotKey(boardId), context.previous);
      setMoveMenu(null);
      const reason = error instanceof ApiError ? error.message : "Could not move the card";
      showToast("error", `Move of #${input.cardNumber} reverted: ${reason}`);
      focusCard(input.taskId);
    },
    onSettled: (_task, _error, input) => {
      void queryClient.invalidateQueries({ queryKey: snapshotKey(boardId) });
      void queryClient.invalidateQueries({ queryKey: ["task-transitions", input.taskId] });
    },
  });

  // Cancellation removes the card from active work, so the board snapshot is
  // updated optimistically and rolled back if the server rejects the call.
  const cancelMutation = useMutation({
    mutationFn: (input: { taskId: string; reason: string }) => cancelTask(input.taskId, input.reason),
    onMutate: async (input) => {
      await queryClient.cancelQueries({ queryKey: snapshotKey(boardId) });
      const previous = queryClient.getQueryData<BoardSnapshot>(snapshotKey(boardId));
      if (previous) {
        queryClient.setQueryData<BoardSnapshot>(snapshotKey(boardId), {
          ...previous,
          columns: previous.columns.map((column) => ({
            ...column,
            cards: column.cards.filter((card) => card.id !== input.taskId),
          })),
          total: Math.max(0, previous.total - 1),
        });
      }
      return { previous };
    },
    onError: (error, input, context) => {
      if (context?.previous) queryClient.setQueryData(snapshotKey(boardId), context.previous);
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

  const rescheduleMutation = useMutation({
    mutationFn: (input: RescheduleInput) =>
      updateTask(
        input.card.id,
        input.dueDate ? { due_date: input.dueDate } : { clear_due_date: true },
        input.card.version,
      ),
    onMutate: async (input) => {
      await queryClient.cancelQueries({ queryKey: snapshotKey(boardId) });
      const previous = queryClient.getQueryData<BoardSnapshot>(snapshotKey(boardId));
      if (previous) {
        queryClient.setQueryData(
          snapshotKey(boardId),
          rescheduleCardInSnapshot(previous, input.card.id, input.dueDate),
        );
      }
      return { previous };
    },
    onSuccess: (_task, input) => {
      const label = input.dueDate ? new Date(input.dueDate).toLocaleDateString() : "unscheduled";
      announce(`#${input.card.number} moved to ${label}.`);
    },
    onError: (error, input, context) => {
      if (context?.previous) queryClient.setQueryData(snapshotKey(boardId), context.previous);
      const reason = error instanceof ApiError ? error.message : "Could not change the due date";
      showToast("error", `Reschedule of #${input.card.number} reverted: ${reason}`);
    },
    onSettled: (_task, _error, input) => {
      void queryClient.invalidateQueries({ queryKey: snapshotKey(boardId) });
      void queryClient.invalidateQueries({ queryKey: ["task", input.card.id] });
      void queryClient.invalidateQueries({ queryKey: ["tasks"] });
    },
  });
  const nameById = useMemo(() => {
    const map = new Map<string, string>();
    for (const item of identitiesQuery.data ?? []) {
      map.set(item.id, item.display_name || item.username || item.id);
    }
    return map;
  }, [identitiesQuery.data]);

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

  const allCards = useMemo(
    () => snapshotQuery.data?.columns.flatMap((column) => column.cards) ?? [],
    [snapshotQuery.data],
  );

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

  const filteredColumns = useMemo(() => {
    const snapshot = snapshotQuery.data;
    if (!snapshot) return [];
    const nameOf = (id: string) => nameById.get(id) ?? id;
    return snapshot.columns.map((column) => {
      const cards = column.cards.filter((card) => matchesFilters(card, filters, { assigneeName: nameOf }));
      // Reuse the snapshot object when nothing was filtered out so memoized
      // columns and cards keep their identity across unrelated updates.
      return cards.length === column.cards.length ? column : { ...column, cards };
    });
  }, [snapshotQuery.data, filters, nameById]);

  const visibleCount = filteredColumns.reduce((sum, column) => sum + column.cards.length, 0);
  const totalCount = snapshotQuery.data?.total ?? 0;
  const allFilteredCards = useMemo(
    () => filteredColumns.flatMap((column) => column.cards),
    [filteredColumns],
  );
  const filtersActive = countActiveFilters(filters) > 0;

  const columnLabelByState = (state: string) =>
    snapshotQuery.data?.columns.find((column) => column.column.state_keys.includes(state))?.column.label;

  const loadTransitions = (taskId: string) =>
    queryClient.fetchQuery({
      queryKey: ["task-transitions", taskId],
      queryFn: () => getTaskTransitions(taskId),
      staleTime: 10_000,
    });

  const requestMoveToColumn = async (card: CardData, column: ColumnWithCards) => {
    let transitions: WorkflowTransition[];
    try {
      transitions = await loadTransitions(card.id);
    } catch (error) {
      const message = error instanceof ApiError ? error.message : "Could not load workflow transitions";
      showToast("error", message);
      return;
    }
    const candidates = transitions.filter((transition) => column.column.state_keys.includes(transition.to));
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
    // Only offer moves that land in a board column; otherwise the card
    // would leave the board view entirely.
    const boardTransitions = transitions.filter((transition) => boardStates.has(transition.to));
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
    const card = allCards.find((item) => item.id === cardId);
    if (!card) return;
    if (column.column.state_keys.includes(card.state_key)) return;
    void requestMoveToColumn(card, column);
  });

  const handleOpenCard = useCallback((cardId: string) => setDrawerTaskId(cardId), []);
  const handleCloseDrawer = useCallback(() => setDrawerTaskId(null), []);
  const handleCancelCard = useCallback((card: CardData) => setCancelCard(card), []);
  const cardKey = useCallback((card: CardData) => card.id, []);

  const renderCard = useCallback(
    (card: CardData) => (
      <BoardCard
        card={card}
        nameById={nameById}
        dragging={draggingCardId === card.id}
        onOpen={handleOpenCard}
        onDragStart={handleDragStart}
        onDragEnd={handleDragEnd}
        onKeyboardMove={handleKeyboardMove}
        onCancel={handleCancelCard}
      />
    ),
    [nameById, draggingCardId, handleOpenCard, handleDragStart, handleDragEnd, handleKeyboardMove, handleCancelCard],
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
          Press Enter to open a card, M to open the move menu, or the left and right arrow keys to move it between
          columns.
        </p>
      ) : null}
      <BoardToolbar
        title={snapshotQuery.data?.definition.name ?? terms.board}
        cardCount={visibleCount}
        totalCount={totalCount}
        createLabel={`New ${terms.task}`}
        onCreateTask={() => setCreateOpen(true)}
        filters={filters}
        onChangeFilters={changeFilters}
        typeOptions={typeOptions}
        priorityOptions={priorityOptions}
        assigneeOptions={assigneeOptions}
        tagOptions={tagOptions}
        panelOpen={filterPanelOpen}
        onTogglePanel={() => setFilterPanelOpen((open) => !open)}
        viewsMenu={
          <SavedViewsMenu
            controller={savedViews}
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
        }
        views={views}
        activeView={activeView}
        onChangeView={changeView}
      />

      <div className="sr-only" role="status" aria-live="polite" aria-atomic="true">
        {announcement}
      </div>

      {snapshotQuery.isLoading ? (
        <div className="flex flex-1 items-center justify-center">
          <Spinner />
        </div>
      ) : snapshotQuery.isError ? (
        <div className="flex flex-1 items-center justify-center p-6">
          <EmptyState
            title="Board unavailable"
            description={snapshotQuery.error instanceof ApiError ? snapshotQuery.error.message : "Failed to load board"}
          />
        </div>
      ) : filteredColumns.length === 0 ? (
        <div className="flex flex-1 items-center justify-center p-6">
          <EmptyState title="This board has no columns" description="Configure its columns in the Board Designer." />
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
        <BoardListView
          columns={filteredColumns}
          assigneeNames={nameById}
          filtersActive={filtersActive}
          onOpenCard={(cardId) => setDrawerTaskId(cardId)}
          onClearFilters={() => changeFilters(emptyFilters())}
        />
      ) : activeView === "calendar" ? (
        <CalendarView
          cards={allFilteredCards}
          assigneeNames={nameById}
          filtersActive={filtersActive}
          pendingCardId={rescheduleMutation.isPending ? (rescheduleMutation.variables?.card.id ?? null) : null}
          onOpenTask={(cardId) => setDrawerTaskId(cardId)}
          onReschedule={(card, dueDate) => rescheduleMutation.mutate({ card, dueDate })}
          onClearFilters={() => changeFilters(emptyFilters())}
        />
      ) : (
        <div className="min-h-0 flex-1">
          <div className="h-full overflow-x-auto p-4">
            <div className="flex h-full min-w-max gap-4">
              {filteredColumns.map((column) => (
                <BoardColumn
                  key={column.column.key}
                  column={column}
                  dragOver={dragOverColumn === column.column.key}
                  onDragOver={handleDragOverColumn}
                  onDragLeave={handleDragLeaveColumn}
                  onDrop={handleDrop}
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

      <TaskDrawerLazy taskId={drawerTaskId} onClose={handleCloseDrawer} />
      <CreateTaskDialog
        open={createOpen}
        onClose={() => setCreateOpen(false)}
        workspaceId={workspaceId}
        defaultBoardId={boardId}
      />

      {toast ? <Toast key={toast.id} message={toast.message} kind={toast.kind} onDismiss={dismissToast} /> : null}
    </div>
  );
}
