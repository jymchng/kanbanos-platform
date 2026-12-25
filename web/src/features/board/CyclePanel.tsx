import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import { Button } from "@/components/ui/Button";
import { Input } from "@/components/ui/Input";
import { Select } from "@/components/ui/Select";
import {
  assignTaskToCycle,
  createCycle,
  getBoardVelocity,
  getCycleBurndown,
  listCycleTasks,
  listCycles,
  rollForwardCycle,
  unassignTaskFromCycle,
  type BoardVelocity,
  type Card,
  type Cycle,
  type CycleBurndown,
  type CycleTask,
} from "@/lib/api";
import { formatNumber } from "@/lib/format";
import { BurndownChart, VelocityChart } from "./CycleCharts";
import { TaskLink, useReturnFocusToTaskLink } from "./TaskLink";

export interface CyclePanelProps {
  boardId: string;
  cards: Card[];
  /** Called after an assignment or roll-forward so the board can refresh. */
  onChanged?: () => void;
  /** The card in the board's drawer, whichever part of the board opened it. */
  openTaskId: string | null;
  onOpenCard: (taskId: string) => void;
}

function errorText(error: unknown): string {
  return error instanceof Error ? error.message : String(error);
}

/**
 * Cycle (sprint) planning strip above a board: pick a cycle, roll incomplete
 * cards forward, assign cards and read the burndown/velocity charts.
 */
export function CyclePanel({ boardId, cards, onChanged, openTaskId, onOpenCard }: CyclePanelProps) {
  const [open, setOpen] = useState(false);
  const [cycles, setCycles] = useState<Cycle[]>([]);
  const [cycleId, setCycleId] = useState("");
  const [cycleTasks, setCycleTasks] = useState<CycleTask[]>([]);
  const [burndown, setBurndown] = useState<CycleBurndown | null>(null);
  const [velocity, setVelocity] = useState<BoardVelocity | null>(null);
  const [cardId, setCardId] = useState("");
  const [name, setName] = useState("");
  const [startsAt, setStartsAt] = useState("");
  const [endsAt, setEndsAt] = useState("");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [notice, setNotice] = useState<string | null>(null);

  // Only a card opened from this list gives focus back to it. The drawer may
  // have changed that card, so the cycle is read again when it closes.
  const [openedId, setOpenedId] = useState<string | null>(null);
  const [revision, setRevision] = useState(0);
  const cycleTaskIds = useMemo(() => cycleTasks.map((task) => task.id), [cycleTasks]);
  const headingRef = useRef<HTMLHeadingElement>(null);
  useReturnFocusToTaskLink(openedId === openTaskId ? openedId : null, cycleTaskIds, headingRef);
  useEffect(() => {
    if (openTaskId || !openedId) return;
    setOpenedId(null);
    setRevision((value) => value + 1);
  }, [openTaskId, openedId]);

  const sortedCards = useMemo(() => [...cards].sort((a, b) => a.number - b.number), [cards]);

  const loadCycles = useCallback(async () => {
    try {
      const list = await listCycles(boardId);
      setCycles(list);
      setCycleId((current) =>
        current && list.some((cycle) => cycle.id === current) ? current : (list[0]?.id ?? ""),
      );
    } catch (error) {
      setError(errorText(error));
    }
  }, [boardId]);

  const loadVelocity = useCallback(async () => {
    try {
      setVelocity(await getBoardVelocity(boardId));
    } catch (error) {
      setError(errorText(error));
    }
  }, [boardId]);

  const loadCycleDetail = useCallback(async (id: string) => {
    const [nextBurndown, nextTasks] = await Promise.all([getCycleBurndown(id), listCycleTasks(id)]);
    setBurndown(nextBurndown);
    setCycleTasks(nextTasks);
  }, []);

  useEffect(() => {
    void loadCycles();
  }, [loadCycles]);

  useEffect(() => {
    if (!open) return;
    void loadVelocity();
  }, [open, loadVelocity]);

  useEffect(() => {
    if (!open || !cycleId) {
      setBurndown(null);
      setCycleTasks([]);
      return;
    }
    let alive = true;
    Promise.all([getCycleBurndown(cycleId), listCycleTasks(cycleId)])
      .then(([nextBurndown, nextTasks]) => {
        if (!alive) return;
        setBurndown(nextBurndown);
        setCycleTasks(nextTasks);
      })
      .catch((error) => {
        if (alive) setError(errorText(error));
      });
    return () => {
      alive = false;
    };
  }, [open, cycleId, revision]);

  const run = async (action: () => Promise<void>) => {
    setBusy(true);
    setError(null);
    setNotice(null);
    try {
      await action();
    } catch (error) {
      setError(errorText(error));
    } finally {
      setBusy(false);
    }
  };

  const create = () =>
    void run(async () => {
      const cycle = await createCycle(boardId, {
        name: name.trim(),
        ...(startsAt ? { starts_at: new Date(startsAt).toISOString() } : {}),
        ...(endsAt ? { ends_at: new Date(endsAt).toISOString() } : {}),
      });
      setName("");
      setStartsAt("");
      setEndsAt("");
      await loadCycles();
      setCycleId(cycle.id);
      setNotice(`Created ${cycle.name}.`);
    });

  const assign = () =>
    void run(async () => {
      if (!cycleId || !cardId) return;
      await assignTaskToCycle(cycleId, cardId);
      await loadCycleDetail(cycleId);
      setCardId("");
      setNotice("Card assigned to the cycle.");
      onChanged?.();
    });

  const remove = (taskId: string) =>
    void run(async () => {
      if (!cycleId) return;
      await unassignTaskFromCycle(cycleId, taskId);
      await loadCycleDetail(cycleId);
      setNotice("Card removed from the cycle.");
      onChanged?.();
    });

  const roll = () =>
    void run(async () => {
      if (!cycleId) return;
      const result = await rollForwardCycle(cycleId);
      setNotice(
        `Rolled ${formatNumber(result.moved)} incomplete card${result.moved === 1 ? "" : "s"} into the next cycle.`,
      );
      await loadCycles();
      await loadVelocity();
      setCycleId(result.to_cycle_id);
      onChanged?.();
    });

  return (
    <section className="border-b border-slate-800 bg-slate-950/70">
      <div className="flex flex-wrap items-center gap-2 px-3 py-2 md:px-4">
        <button
          type="button"
          aria-expanded={open}
          aria-controls="board-cycle-panel"
          onClick={() => setOpen((value) => !value)}
          className="inline-flex items-center gap-1.5 rounded border border-slate-700 bg-slate-900 px-2 py-1 text-xs font-semibold text-slate-200 hover:border-slate-600 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-indigo-500"
        >
          Cycles
          {cycles.length > 0 ? (
            <span className="rounded-full bg-indigo-600 px-1.5 text-[10px] text-white">{formatNumber(cycles.length)}</span>
          ) : null}
        </button>
        {cycles.length > 0 ? (
          <span className="truncate text-[11px] text-slate-500">
            {cycles.find((cycle) => cycle.id === cycleId)?.name ?? "Select a cycle"}
          </span>
        ) : (
          <span className="text-[11px] text-slate-500">No cycles yet</span>
        )}
        {notice ? <span className="text-[11px] text-emerald-300">{notice}</span> : null}
        {error ? (
          <span role="alert" className="text-[11px] text-red-300">
            {error}
          </span>
        ) : null}
      </div>

      {open ? (
        <div id="board-cycle-panel" className="grid gap-4 border-t border-slate-800 p-3 md:grid-cols-2 xl:grid-cols-4">
          <div className="space-y-2">
            <h3 className="text-[10px] font-semibold uppercase tracking-wide text-slate-500">Cycle</h3>
            <Select
              aria-label="Cycle"
              value={cycleId}
              onChange={(event) => setCycleId(event.target.value)}
              disabled={cycles.length === 0}
            >
              {cycles.length === 0 ? <option value="">No cycles</option> : null}
              {cycles.map((cycle) => (
                <option key={cycle.id} value={cycle.id}>
                  {cycle.name}
                </option>
              ))}
            </Select>
            <Button size="sm" variant="outline" onClick={roll} disabled={busy || !cycleId}>
              Roll incomplete cards forward
            </Button>
            <div className="space-y-1.5 border-t border-slate-800 pt-2">
              <Input
                aria-label="New cycle name"
                placeholder="Sprint name"
                value={name}
                onChange={(event) => setName(event.target.value)}
              />
              <div className="flex gap-1.5">
                <Input
                  aria-label="New cycle start"
                  type="date"
                  value={startsAt}
                  onChange={(event) => setStartsAt(event.target.value)}
                />
                <Input
                  aria-label="New cycle end"
                  type="date"
                  value={endsAt}
                  onChange={(event) => setEndsAt(event.target.value)}
                />
              </div>
              <Button size="sm" onClick={create} disabled={busy || !name.trim()}>
                Create cycle
              </Button>
            </div>
          </div>

          <div className="space-y-2">
            <h3 className="text-[10px] font-semibold uppercase tracking-wide text-slate-500">Burndown</h3>
            {burndown ? <BurndownChart burndown={burndown} /> : <p className="text-xs text-slate-500">Pick a cycle.</p>}
          </div>

          <div className="space-y-2">
            <h3 className="text-[10px] font-semibold uppercase tracking-wide text-slate-500">Velocity</h3>
            {velocity ? <VelocityChart velocity={velocity} /> : <p className="text-xs text-slate-500">Loading…</p>}
          </div>

          <div className="space-y-2">
            <h3
              ref={headingRef}
              tabIndex={-1}
              className="text-[10px] font-semibold uppercase tracking-wide text-slate-500"
            >
              Cards in cycle
            </h3>
            <Select aria-label="Card to assign" value={cardId} onChange={(event) => setCardId(event.target.value)}>
              <option value="">Pick a card…</option>
              {sortedCards.map((card) => (
                <option key={card.id} value={card.id}>
                  #{card.number} {card.title}
                </option>
              ))}
            </Select>
            <Button size="sm" onClick={assign} disabled={busy || !cycleId || !cardId}>
              Assign to cycle
            </Button>
            {cycleTasks.length === 0 ? (
              <p className="text-xs text-slate-500">No cards in this cycle.</p>
            ) : (
              <ul aria-label="Cards in cycle" className="space-y-1">
                {cycleTasks.map((task) => (
                  <li key={task.id} className="flex items-center gap-2 text-[11px]">
                    <TaskLink
                      taskId={task.id}
                      onOpen={() => {
                        setOpenedId(task.id);
                        onOpenCard(task.id);
                      }}
                      className="min-w-0 flex-1 text-slate-300 hover:underline"
                    >
                      #{task.number} {task.title}
                    </TaskLink>
                    <button
                      type="button"
                      aria-label={`Remove ${task.title} from cycle`}
                      onClick={() => remove(task.id)}
                      disabled={busy}
                      className="shrink-0 text-slate-500 hover:text-red-300"
                    >
                      Remove
                    </button>
                  </li>
                ))}
              </ul>
            )}
          </div>
        </div>
      ) : null}
    </section>
  );
}
