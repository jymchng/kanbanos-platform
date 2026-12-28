import { Suspense, useEffect, useMemo, useRef, useState } from "react";
import { lazyPart } from "@/lib/lazyPart";
import { useParams, useSearchParams } from "react-router-dom";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import {
  getTask,
  listTriage,
  triageTasks,
  type Task,
  type TriageAction,
  type TriageBatch,
} from "@/lib/api";
import { AssigneePicker } from "@/features/board/AssigneePicker";
import { CardPicker } from "@/features/task/CardPicker";
import { drawerTaskFromParams, withDrawerTask } from "@/features/board/boardTaskParam";
import { TaskLink, useReturnFocusToTaskLink } from "@/features/board/TaskLink";
import { Badge, priorityVariant } from "@/components/ui/Badge";
import { getPrefetchBudget } from "@/lib/prefetchBudget";
import { useListPrefetch } from "@/lib/useListPrefetch";
import { Button } from "@/components/ui/Button";
import { Dialog } from "@/components/ui/Dialog";
import { EmptyState } from "@/components/ui/EmptyState";
import { ErrorState } from "@/components/ui/ErrorState";
import { Skeleton } from "@/components/ui/Skeleton";
import { Textarea } from "@/components/ui/Textarea";
import { formatDateTime, formatNumber } from "@/lib/format";
import {
  emptyTriageDraft,
  toggleAll,
  toggleId,
  triageActionLabel,
  triageBatchSummary,
  triageValidationError,
  type TriageDraft,
} from "./triageHelpers";

const TaskDrawer = lazyPart(() => import("@/features/task/TaskDrawer"));

interface Decision {
  action: TriageAction;
  taskIds: string[];
}

export default function TriagePage() {
  const params = useParams();
  const workspaceId = params.workspaceId ?? "";
  const queryClient = useQueryClient();
  const listIntent = useListPrefetch((taskId) => {
    void getPrefetchBudget(queryClient).prefetch({
      queryKey: ["task", taskId],
      queryFn: ({ signal }) => getTask(taskId, signal),
    });
  });
  const [selected, setSelected] = useState<string[]>([]);
  const [decision, setDecision] = useState<Decision | null>(null);
  const [draft, setDraft] = useState<TriageDraft>(emptyTriageDraft);
  const [notice, setNotice] = useState<string | null>(null);

  const inbox = useQuery({
    queryKey: ["triage", workspaceId],
    queryFn: () => listTriage({ workspace_id: workspaceId || undefined, limit: 100 }),
    enabled: workspaceId !== "",
  });

  const decide = useMutation({
    mutationFn: triageTasks,
    onSuccess: (batch: TriageBatch) => {
      setNotice(triageBatchSummary(batch, cards));
      setDecision(null);
      setDraft(emptyTriageDraft);
      setSelected([]);
      void queryClient.invalidateQueries({ queryKey: ["triage", workspaceId] });
      void queryClient.invalidateQueries({ queryKey: ["tasks"] });
      // Accepted cards join their board and leave its hidden-in-triage count.
      void queryClient.invalidateQueries({ queryKey: ["board-snapshot"] });
    },
    onError: (error: Error) => setNotice(error.message),
  });

  // Accept needs no further answer, so the button of a card decides at once.
  const [accepting, setAccepting] = useState<string[]>([]);
  const accept = useMutation({
    mutationFn: async (card: Task) => {
      const { results } = await triageTasks({ action: "accept", task_ids: [card.id] });
      if (!results[0]?.task) throw new Error(results[0]?.error ?? "The server did not accept the card");
    },
    onMutate: (card) => {
      setNotice(null);
      setAccepting((ids) => [...ids, card.id]);
    },
    onSuccess: (_, card) => {
      setNotice(`#${card.number} accepted.${card.board_id ? " It is on its board now." : ""}`);
      setSelected((ids) => ids.filter((id) => id !== card.id));
    },
    onError: (error: Error, card) => setNotice(`#${card.number} was not accepted: ${error.message}`),
    onSettled: async (_data, _error, card) => {
      void queryClient.invalidateQueries({ queryKey: ["tasks"] });
      void queryClient.invalidateQueries({ queryKey: ["board-snapshot"] });
      await queryClient.invalidateQueries({ queryKey: ["triage", workspaceId] });
      setAccepting((ids) => ids.filter((id) => id !== card.id));
    },
  });

  const cards = useMemo(() => inbox.data ?? [], [inbox.data]);
  const cardIds = useMemo(() => cards.map((card) => card.id), [cards]);
  // The open card is part of the URL, so its link also works in a new tab.
  const [searchParams, setSearchParams] = useSearchParams();
  const openTaskId = drawerTaskFromParams(searchParams);
  const showTask = (taskId: string | null) =>
    setSearchParams(withDrawerTask(searchParams, taskId), { replace: true });
  const closeDrawer = () => {
    showTask(null);
    // The drawer may have changed the card, or taken it out of the inbox.
    void queryClient.invalidateQueries({ queryKey: ["triage", workspaceId] });
  };
  const headingRef = useRef<HTMLHeadingElement>(null);
  useReturnFocusToTaskLink(openTaskId, cardIds, headingRef);
  // A decided card leaves the list and takes the focus with it. The next card
  // gets it, so a keyboard user can go on.
  const listRef = useRef<HTMLUListElement>(null);
  const shownIds = useRef<string[]>([]);
  const focusedId = useRef<string | undefined>(undefined);
  useEffect(() => {
    const index = shownIds.current.indexOf(focusedId.current ?? "");
    shownIds.current = cardIds;
    if (index < 0 || cardIds.includes(focusedId.current ?? "")) return;
    focusedId.current = undefined;
    if (document.activeElement && document.activeElement !== document.body) return;
    const rows = listRef.current?.querySelectorAll<HTMLElement>("[data-first-action]");
    (rows?.[Math.min(index, rows.length - 1)] ?? headingRef.current)?.focus();
  }, [cardIds]);
  const allSelected = cardIds.length > 0 && cardIds.every((id) => selected.includes(id));
  const validation = decision ? triageValidationError(decision.action, draft) : null;

  const openDecision = (action: TriageAction, taskIds: string[]) => {
    if (taskIds.length === 0) return;
    setNotice(null);
    setDraft(emptyTriageDraft);
    setDecision({ action, taskIds });
  };

  const submit = () => {
    if (!decision || validation) return;
    decide.mutate({
      action: decision.action,
      task_ids: decision.taskIds,
      assignee_ids: decision.action === "assign" ? draft.assigneeIds : undefined,
      duplicate_of_task_id: decision.action === "duplicate" ? draft.duplicateOfTaskId.trim() : undefined,
      note: draft.note.trim() || undefined,
    });
  };

  return (
    <div className="mx-auto max-w-5xl space-y-4 px-4 py-6 md:px-6">
      <div className="flex flex-wrap items-center gap-2">
        <h1 ref={headingRef} tabIndex={-1} className="text-sm font-bold uppercase tracking-[0.12em] text-slate-200">Triage inbox</h1>
        <Badge variant="slate">{formatNumber(inbox.data?.total ?? 0)}</Badge>
        <p className="text-xs text-slate-500">
          New cards wait here. Boards do not show them until they are accepted or assigned.
        </p>
      </div>

      {notice ? (
        <div role="status" className="rounded border border-slate-700 bg-slate-900 px-3 py-2 text-xs text-slate-300">
          {notice}
        </div>
      ) : null}

      <div className="flex flex-wrap items-center gap-2 rounded border border-slate-800 bg-slate-900/60 px-3 py-2">
        <label className="flex items-center gap-2 text-xs text-slate-400">
          <input
            type="checkbox"
            aria-label="Select every card in the inbox"
            checked={allSelected}
            onChange={() => setSelected(toggleAll(selected, cardIds))}
          />
          <span role="status" aria-live="polite" aria-atomic="true">
            {selected.length > 0 ? `${formatNumber(selected.length)} selected` : "Select all"}
          </span>
        </label>
        <div className="ml-auto flex flex-wrap gap-1.5">
          {(["accept", "assign", "duplicate", "decline"] as TriageAction[]).map((action) => (
            <Button
              key={action}
              size="sm"
              variant={action === "decline" ? "danger" : action === "accept" ? "primary" : "secondary"}
              disabled={selected.length === 0}
              onClick={() => openDecision(action, selected)}
            >
              {triageActionLabel(action)}
            </Button>
          ))}
        </div>
      </div>

      {inbox.isLoading ? (
        <div className="space-y-2" aria-label="Loading triage inbox">
          {[0, 1, 2].map((row) => (
            <Skeleton key={row} className="h-16 w-full" />
          ))}
        </div>
      ) : inbox.isError ? (
        <ErrorState title="Could not load the triage inbox" onRetry={() => void inbox.refetch()} />
      ) : cards.length === 0 ? (
        <EmptyState
          title="Inbox zero"
          description="Every incoming card has been triaged. New unassigned cards will appear here."
        />
      ) : (
        <ul
          {...listIntent}
          ref={listRef}
          onClickCapture={(event) => {
            // Links have their own way back, see useReturnFocusToTaskLink.
            const button = (event.target as HTMLElement).closest("button");
            focusedId.current = button?.closest<HTMLElement>("li")?.dataset.prefetchId;
          }}
          className="divide-y divide-slate-800 rounded border border-slate-800">
          {cards.map((card: Task) => (
            <li key={card.id} data-prefetch-id={card.id} className="flex flex-wrap items-center gap-3 px-3 py-2.5">
              <input
                type="checkbox"
                aria-label={`Select ${card.title}`}
                checked={selected.includes(card.id)}
                onChange={() => setSelected((ids) => toggleId(ids, card.id))}
              />
              <div className="min-w-0 flex-1">
                <div className="flex flex-wrap items-center gap-1.5">
                  <span className="font-mono text-[11px] text-slate-500">#{card.number}</span>
                  <TaskLink taskId={card.id} onOpen={() => showTask(card.id)} className="text-sm text-slate-200 hover:underline">
                    {card.title}
                  </TaskLink>
                  <Badge variant="slate">{card.type_key}</Badge>
                  {card.priority ? <Badge variant={priorityVariant(card.priority)}>{card.priority}</Badge> : null}
                </div>
                <p className="mt-0.5 truncate text-[11px] text-slate-500">
                  {card.state_key} · created {formatDateTime(card.created_at)}
                  {card.assignee_ids?.length ? ` · ${formatNumber(card.assignee_ids.length)} assignee(s)` : " · unassigned"}
                </p>
              </div>
              {/* On a phone the buttons get their own line, or the title has no room. */}
              <div className="flex w-full flex-wrap gap-1 ps-7 sm:w-auto sm:ps-0">
                <Button
                  size="sm"
                  variant="primary"
                  data-first-action
                  aria-disabled={accepting.includes(card.id)}
                  onClick={() => {
                    if (!accepting.includes(card.id)) accept.mutate(card);
                  }}
                >
                  {accepting.includes(card.id) ? "Accepting…" : "Accept"}
                </Button>
                <Button size="sm" variant="secondary" onClick={() => openDecision("assign", [card.id])}>
                  Assign
                </Button>
                <Button size="sm" variant="secondary" onClick={() => openDecision("duplicate", [card.id])}>
                  Duplicate
                </Button>
                <Button size="sm" variant="danger" onClick={() => openDecision("decline", [card.id])}>
                  Decline
                </Button>
              </div>
            </li>
          ))}
        </ul>
      )}

      <Dialog
        open={decision !== null}
        onClose={() => setDecision(null)}
        title={decision ? `${triageActionLabel(decision.action)} ${formatNumber(decision.taskIds.length)} card${decision.taskIds.length === 1 ? "" : "s"}` : "Triage"}
        widthClassName="max-w-lg"
      >
        {decision ? (
          <div className="space-y-3">
            {decision.action === "assign" ? (
              <div>
                <p className="mb-1 text-xs text-slate-400">Assignees</p>
                <AssigneePicker
                  open
                  selectedIds={draft.assigneeIds}
                  onToggle={(id) => setDraft((d) => ({ ...d, assigneeIds: toggleId(d.assigneeIds, id) }))}
                />
              </div>
            ) : null}

            {decision.action === "duplicate" ? (
              <CardPicker
                workspaceId={workspaceId}
                label="Original card"
                excludeIds={decision.taskIds}
                onChange={(taskId) => setDraft((d) => ({ ...d, duplicateOfTaskId: taskId }))}
              />
            ) : null}

            <label className="block text-xs text-slate-400">
              {decision.action === "decline" ? "Reason (required)" : "Note (optional)"}
              <Textarea
                data-autofocus={decision.action === "decline" ? true : undefined}
                className="mt-1"
                rows={3}
                value={draft.note}
                onChange={(event) => setDraft((d) => ({ ...d, note: event.target.value }))}
                placeholder={decision.action === "decline" ? "Why is this card declined?" : "Context for the decision"}
              />
            </label>

            {validation ? <p className="text-xs text-amber-400">{validation}</p> : null}
            {decide.isError ? <p className="text-xs text-red-400">{decide.error.message}</p> : null}

            <div className="flex justify-end gap-2">
              <Button variant="secondary" onClick={() => setDecision(null)}>
                Cancel
              </Button>
              <Button
                variant={decision.action === "decline" ? "danger" : "primary"}
                disabled={validation !== null || decide.isPending}
                onClick={submit}
              >
                {decide.isPending ? "Applying…" : triageActionLabel(decision.action)}
              </Button>
            </div>
          </div>
        ) : null}
      </Dialog>

      {openTaskId ? (
        <Suspense fallback={null}>
          <TaskDrawer taskId={openTaskId} onClose={closeDrawer} />
        </Suspense>
      ) : null}
    </div>
  );
}
