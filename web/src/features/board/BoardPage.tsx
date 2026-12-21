import { DragEvent, useEffect, useMemo, useState } from "react";
import { useParams } from "react-router-dom";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import {
  ApiError,
  BoardSnapshot,
  Card as BoardCard,
  cancelTask,
  ColumnWithCards,
  getBoardSnapshot,
  getTaskTransitions,
  listIdentities,
  listTaskTypes,
  transitionTask,
  WorkflowTransition,
} from "@/lib/api";
import { DomainEvent, wsClient } from "@/lib/ws";
import { useTerminology } from "@/lib/terminology";
import TaskDrawer from "@/features/task/TaskDrawer";
import { CancelTaskDialog } from "@/features/task/CancelTaskDialog";
import { CreateTaskDialog } from "@/features/board/CreateTaskDialog";
import { Badge, priorityVariant } from "@/components/ui/Badge";
import { Button } from "@/components/ui/Button";
import { Input } from "@/components/ui/Input";
import { Select } from "@/components/ui/Select";
import { Spinner } from "@/components/ui/Spinner";
import { EmptyState } from "@/components/ui/EmptyState";
import { Toast } from "@/components/ui/Toast";
import { cn } from "@/components/ui/cn";

function formatDate(iso?: string | null): string {
  if (!iso) return "";
  const date = new Date(iso);
  return Number.isNaN(date.getTime()) ? "" : date.toLocaleDateString();
}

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

interface BoardColumnCardProps {
  card: BoardCard;
  assigneeNames: string[];
  onDragStart: (event: DragEvent<HTMLDivElement>, cardId: string) => void;
  onOpen: (cardId: string) => void;
  onCancel: (card: BoardCard) => void;
  dragging: boolean;
}

function BoardColumnCard({ card, assigneeNames, onDragStart, onOpen, onCancel, dragging }: BoardColumnCardProps) {
  const [menuOpen, setMenuOpen] = useState(false);
  const isCancelled = Boolean(card.cancelled_at);
  return (
    <div
      draggable
      onDragStart={(event) => onDragStart(event, card.id)}
      onClick={() => onOpen(card.id)}
      className={cn(
        "cursor-grab rounded-lg border bg-slate-900 p-3 transition-colors hover:border-indigo-700/60 active:cursor-grabbing",
        isCancelled ? "border-red-900/70 bg-red-950/20" : "border-slate-800",
        dragging && "opacity-40",
      )}
    >
      <div className="flex items-center justify-between gap-2">
        <span className="text-xs text-slate-500">#{card.number}</span>
        <div className="flex items-center gap-1">
          <Badge variant="indigo">{card.type_key}</Badge>
          {card.priority ? <Badge variant={priorityVariant(card.priority)}>{card.priority}</Badge> : null}
          {isCancelled ? (
            <Badge variant="red" title={card.cancel_reason}>
              cancelled
            </Badge>
          ) : null}
          <div className="relative">
            <button
              type="button"
              aria-label={`Actions for card #${card.number}`}
              aria-expanded={menuOpen}
              onClick={(event) => {
                event.stopPropagation();
                setMenuOpen((open) => !open);
              }}
              onMouseDown={(event) => event.stopPropagation()}
              className="rounded p-0.5 text-slate-500 hover:bg-slate-800 hover:text-slate-200"
            >
              <svg viewBox="0 0 20 20" fill="currentColor" className="h-4 w-4" aria-hidden="true">
                <circle cx="4" cy="10" r="1.6" />
                <circle cx="10" cy="10" r="1.6" />
                <circle cx="16" cy="10" r="1.6" />
              </svg>
            </button>
            {menuOpen ? (
              <>
                <div
                  className="fixed inset-0 z-10"
                  onClick={(event) => {
                    event.stopPropagation();
                    setMenuOpen(false);
                  }}
                />
                <div className="absolute right-0 top-6 z-20 w-36 rounded-md border border-slate-700 bg-slate-900 py-1 shadow-xl">
                  <button
                    type="button"
                    className="block w-full px-3 py-1.5 text-left text-xs text-red-300 hover:bg-slate-800"
                    onClick={(event) => {
                      event.stopPropagation();
                      setMenuOpen(false);
                      onCancel(card);
                    }}
                  >
                    Cancel card
                  </button>
                </div>
              </>
            ) : null}
          </div>
        </div>
      </div>
      <p className="mt-2 line-clamp-3 text-sm text-slate-100">{card.title}</p>
      {isCancelled && card.cancel_reason ? (
        <p className="mt-1.5 line-clamp-2 text-[11px] italic text-red-300/80">{card.cancel_reason}</p>
      ) : null}
      {(card.tags ?? []).length > 0 ? (
        <div className="mt-2 flex flex-wrap gap-1">
          {(card.tags ?? []).map((tag) => (
            <Badge key={tag} variant="slate">
              {tag}
            </Badge>
          ))}
        </div>
      ) : null}
      <div className="mt-2.5 flex items-center justify-between">
        <div className="flex -space-x-1.5">
          {assigneeNames.map((name, index) => (
            <span
              key={`${card.id}-${index}`}
              title={name}
              className="flex h-6 w-6 items-center justify-center rounded-full border border-slate-700 bg-slate-800 text-[10px] font-semibold text-slate-300"
            >
              {initialsOf(name)}
            </span>
          ))}
          {card.agent_id ? (
            <span
              title={`Agent: ${card.agent_id}`}
              className="flex h-6 w-6 items-center justify-center rounded-full border border-purple-800/60 bg-purple-500/20 text-[10px] font-semibold text-purple-300"
            >
              A
            </span>
          ) : null}
        </div>
        {card.due_date ? (
          <span className={cn("text-xs", isOverdue(card.due_date) ? "text-red-400" : "text-slate-500")}>
            {formatDate(card.due_date)}
          </span>
        ) : null}
      </div>
    </div>
  );
}

export default function BoardPage() {
  const params = useParams();
  const workspaceId = params.workspaceId ?? "";
  const boardId = params.boardId ?? "";
  const queryClient = useQueryClient();
  const terms = useTerminology();

  const [search, setSearch] = useState("");
  const [typeFilter, setTypeFilter] = useState("all");
  const [drawerTaskId, setDrawerTaskId] = useState<string | null>(null);
  const [dragCardId, setDragCardId] = useState<string | null>(null);
  const [dropChoice, setDropChoice] = useState<{
    taskId: string;
    column: ColumnWithCards;
    options: WorkflowTransition[];
  } | null>(null);
  const [createOpen, setCreateOpen] = useState(false);
  const [actionError, setActionError] = useState<string | null>(null);
  const [cancelCard, setCancelCard] = useState<BoardCard | null>(null);
  const [toast, setToast] = useState<string | null>(null);

  const snapshotQuery = useQuery({
    queryKey: ["board-snapshot", boardId],
    queryFn: () => getBoardSnapshot(boardId),
    enabled: boardId !== "",
  });
  const taskTypesQuery = useQuery({ queryKey: ["task-types"], queryFn: listTaskTypes });
  const identitiesQuery = useQuery({ queryKey: ["identities"], queryFn: () => listIdentities({ limit: 500 }) });
  useEffect(() => {
    // "all" matches every tenant event so transitions done elsewhere still
    // refresh this board; the handler filters by event type.
    wsClient.subscribe(["board", "task", "all"], boardId ? [boardId] : []);
    const off = wsClient.onEvent((event: DomainEvent) => {
      if (event.type.startsWith("task.") || event.type.startsWith("board.")) {
        void queryClient.invalidateQueries({ queryKey: ["board-snapshot", boardId] });
      }
    });
    return off;
  }, [boardId, queryClient]);

  const transitionMutation = useMutation({
    mutationFn: (input: { taskId: string; key: string }) => transitionTask(input.taskId, input.key),
    onSuccess: () => {
      setDropChoice(null);
      void queryClient.invalidateQueries({ queryKey: ["board-snapshot", boardId] });
    },
    onError: (error: unknown) => {
      setDropChoice(null);
      setActionError(error instanceof ApiError ? error.message : "Transition failed");
    },
  });

  // Cancellation removes the card from active work, so the board snapshot is
  // updated optimistically and rolled back if the server rejects the call.
  const cancelMutation = useMutation({
    mutationFn: (input: { taskId: string; reason: string }) => cancelTask(input.taskId, input.reason),
    onMutate: async (input) => {
      await queryClient.cancelQueries({ queryKey: ["board-snapshot", boardId] });
      const previous = queryClient.getQueryData<BoardSnapshot>(["board-snapshot", boardId]);
      if (previous) {
        queryClient.setQueryData<BoardSnapshot>(["board-snapshot", boardId], {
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
    onError: (error: unknown, _input, context) => {
      if (context?.previous) queryClient.setQueryData(["board-snapshot", boardId], context.previous);
      setActionError(error instanceof ApiError ? error.message : "Could not cancel the card");
    },
    onSuccess: (task) => {
      setCancelCard(null);
      setToast(`Card #${task.number} cancelled`);
    },
    onSettled: () => {
      void queryClient.invalidateQueries({ queryKey: ["board-snapshot", boardId] });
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
    return selected.map((type) => ({ key: type.key, name: type.name }));
  }, [snapshotQuery.data, taskTypesQuery.data]);

  const filteredColumns = useMemo(() => {
    const snapshot = snapshotQuery.data;
    if (!snapshot) return [];
    const needle = search.trim().toLowerCase();
    return snapshot.columns.map((column) => ({
      ...column,
      cards: column.cards.filter((card) => {
        if (typeFilter !== "all" && card.type_key !== typeFilter) return false;
        if (!needle) return true;
        return (
          card.title.toLowerCase().includes(needle) ||
          String(card.number).includes(needle) ||
          (card.tags ?? []).some((tag) => tag.toLowerCase().includes(needle))
        );
      }),
    }));
  }, [snapshotQuery.data, search, typeFilter]);

  const handleDragStart = (event: DragEvent<HTMLDivElement>, cardId: string) => {
    setDragCardId(cardId);
    event.dataTransfer.setData("text/plain", cardId);
    event.dataTransfer.effectAllowed = "move";
  };

  const handleDrop = async (target: ColumnWithCards) => {
    const taskId = dragCardId;
    setDragCardId(null);
    if (!taskId) return;
    const card = snapshotQuery.data?.columns.flatMap((column) => column.cards).find((item) => item.id === taskId);
    if (!card) return;
    if (target.column.state_keys.includes(card.state_key)) return;
    try {
      const transitions = await queryClient.fetchQuery({
        queryKey: ["task-transitions", taskId],
        queryFn: () => getTaskTransitions(taskId),
        staleTime: 10_000,
      });
      const candidates = transitions.filter((transition) => target.column.state_keys.includes(transition.to));
      if (candidates.length === 1) {
        transitionMutation.mutate({ taskId, key: candidates[0].key });
      } else if (candidates.length > 1) {
        setDropChoice({ taskId, column: target, options: candidates });
      }
    } catch (error) {
      setActionError(error instanceof ApiError ? error.message : "Could not load workflow transitions");
    }
  };

  return (
    <div className="flex h-full flex-col">
      <div className="flex flex-wrap items-center gap-2 border-b border-slate-800 px-4 py-3">
        <h1 className="text-base font-semibold text-slate-100">
          {snapshotQuery.data?.definition.name ?? terms.board}
        </h1>
        {snapshotQuery.data ? (
          <Badge variant="slate">
            {snapshotQuery.data.total} {snapshotQuery.data.total === 1 ? "card" : "cards"}
          </Badge>
        ) : null}
        <div className="ml-auto flex flex-wrap items-center gap-2">
          <Input
            value={search}
            onChange={(event) => setSearch(event.target.value)}
            placeholder="Filter cards..."
            className="w-56"
          />
          <Select
            value={typeFilter}
            onChange={(event) => setTypeFilter(event.target.value)}
            className="w-40"
            aria-label="Filter by type"
          >
            <option value="all">All types</option>
            {typeOptions.map((type) => (
              <option key={type.key} value={type.key}>
                {type.name}
              </option>
            ))}
          </Select>
          <Button onClick={() => setCreateOpen(true)}>New {terms.task}</Button>
        </div>
      </div>

      {actionError ? (
        <div className="flex items-center justify-between gap-3 border-b border-red-900/50 bg-red-950/40 px-4 py-2 text-xs text-red-300">
          <span>{actionError}</span>
          <button type="button" onClick={() => setActionError(null)} className="text-red-400 hover:text-red-200">
            Dismiss
          </button>
        </div>
      ) : null}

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
      ) : (
        <div className="min-h-0 flex-1">
          <div className="h-full overflow-x-auto p-4">
            <div className="flex h-full min-w-max gap-4">
              {filteredColumns.map((column) => (
                <div
                  key={column.column.key}
                  onDragOver={(event) => event.preventDefault()}
                  onDrop={(event) => {
                    event.preventDefault();
                    void handleDrop(column);
                  }}
                  className="flex h-full w-72 flex-col rounded-lg border border-slate-800 bg-slate-900/40"
                >
                  <div className="flex items-center gap-2 border-b border-slate-800 px-3 py-2.5">
                    <span
                      className="h-2.5 w-2.5 rounded-full"
                      style={column.column.color ? { backgroundColor: column.column.color } : undefined}
                    />
                    <span className="truncate text-sm font-medium text-slate-200">{column.column.label}</span>
                    <span className="text-xs text-slate-500">{column.cards.length}</span>
                    {column.wip_limit !== null && column.wip_limit !== undefined ? (
                      <span
                        className={cn(
                          "ml-auto rounded border px-1.5 py-0.5 text-[10px] font-medium",
                          column.over_limit
                            ? "border-red-800 bg-red-500/20 text-red-300"
                            : "border-slate-700 bg-slate-800 text-slate-400",
                        )}
                      >
                        WIP {column.wip_usage}/{column.wip_limit}
                      </span>
                    ) : null}
                  </div>
                  <div className="flex-1 space-y-2 overflow-y-auto p-2">
                    {column.cards.map((card) => (
                      <BoardColumnCard
                        key={card.id}
                        card={card}
                        dragging={dragCardId === card.id}
                        assigneeNames={(card.assignee_ids ?? []).map((id) => nameById.get(id) ?? id)}
                        onDragStart={handleDragStart}
                        onOpen={(cardId) => setDrawerTaskId(cardId)}
                        onCancel={(card) => setCancelCard(card)}
                      />
                    ))}
                    {column.cards.length === 0 ? (
                      <p className="px-1 py-3 text-center text-xs text-slate-600">Drop cards here</p>
                    ) : null}
                  </div>
                </div>
              ))}
            </div>
          </div>
        </div>
      )}

      {dropChoice ? (
        <div
          className="fixed inset-0 z-50 flex items-start justify-center pt-24"
          onClick={() => setDropChoice(null)}
        >
          <div
            className="w-72 rounded-lg border border-slate-700 bg-slate-900 p-4 shadow-xl"
            onClick={(event) => event.stopPropagation()}
          >
            <p className="mb-3 text-sm font-medium text-slate-200">
              Move to {dropChoice.column.column.label}
            </p>
            <div className="flex flex-col gap-2">
              {dropChoice.options.map((transition) => (
                <Button
                  key={transition.key}
                  variant="outline"
                  size="sm"
                  onClick={() =>
                    transitionMutation.mutate({ taskId: dropChoice.taskId, key: transition.key })
                  }
                >
                  {transition.label || transition.key} &rarr; {transition.to}
                </Button>
              ))}
            </div>
          </div>
        </div>
      ) : null}

      <TaskDrawer taskId={drawerTaskId} onClose={() => setDrawerTaskId(null)} />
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
      {toast ? <Toast message={toast} onClose={() => setToast(null)} /> : null}
      <CreateTaskDialog
        open={createOpen}
        onClose={() => setCreateOpen(false)}
        workspaceId={workspaceId}
        defaultBoardId={boardId}
      />
    </div>
  );
}
