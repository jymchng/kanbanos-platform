import { useMemo } from "react";
import type { Card } from "@/lib/api";
import { Button } from "@/components/ui/Button";
import { EmptyState } from "@/components/ui/EmptyState";
import { VirtualList } from "@/components/ui/VirtualList";
import { cn } from "@/components/ui/cn";
import { formatNumber } from "@/lib/format";
import {
  DEFAULT_ASSIGNEE_CAPACITY,
  UNASSIGNED_WORKLOAD,
  WorkloadRow,
  buildWorkload,
  formatPoints,
} from "./workload";

export interface WorkloadViewProps {
  /** Cards after the board filters have been applied. */
  cards: Card[];
  assigneeName?: (id: string) => string;
  filtersActive?: boolean;
  capacity?: number;
  onOpenCard?: (cardId: string) => void;
  onClearFilters?: () => void;
}

function WorkloadRowView({
  row,
  onOpenCard,
}: {
  row: WorkloadRow;
  onOpenCard?: (cardId: string) => void;
}) {
  const percent = row.capacity > 0 ? Math.min(100, Math.round((row.points / row.capacity) * 100)) : 100;
  return (
    <div
      data-testid="workload-row"
      className={cn(
        "border-b border-slate-800 px-3 py-2.5",
        row.overloaded ? "bg-red-950/20" : "bg-slate-900",
      )}
    >
      <div className="flex flex-wrap items-center gap-2">
        <span className="min-w-0 truncate text-sm font-medium text-slate-200">{row.name}</span>
        {row.overloaded ? (
          <span className="rounded border border-red-800 bg-red-950/40 px-1.5 py-0.5 font-mono text-[10px] uppercase tracking-wide text-red-300">
            overloaded
          </span>
        ) : null}
        <span className="ml-auto font-mono text-[11px] text-slate-400">
          {formatPoints(row.points)} / {formatPoints(row.capacity)} pts
        </span>
        <span className="font-mono text-[10px] uppercase tracking-wide text-slate-500">
          {formatNumber(row.openCards)} open
        </span>
      </div>
      <div className="mt-1.5 h-1.5 overflow-hidden rounded bg-slate-800" aria-hidden="true">
        <div
          className={cn("h-full rounded", row.overloaded ? "bg-red-500" : "bg-indigo-500")}
          style={{ width: `${percent}%` }}
        />
      </div>
      <div className="mt-1.5 flex flex-wrap gap-1">
        {row.cards.map((card) => (
          <button
            key={`${row.id}-${card.id}`}
            type="button"
            onClick={() => onOpenCard?.(card.id)}
            title={card.title}
            className="inline-flex min-h-6 max-w-full items-center truncate rounded border border-slate-800 bg-slate-950 px-1.5 py-0.5 text-left text-[10px] text-slate-400 transition-colors hover:border-slate-600 hover:text-slate-200 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-indigo-500"
          >
            <span className="text-slate-500">#{card.number}</span> {card.title}
          </button>
        ))}
      </div>
    </div>
  );
}

/**
 * Assignee workload for the cards currently visible on the board: open cards
 * and points per person, with overload highlighting. The list is virtualized
 * so a tenant with hundreds of assignees still mounts a bounded number of rows.
 */
export function WorkloadView({
  cards,
  assigneeName,
  filtersActive = false,
  capacity = DEFAULT_ASSIGNEE_CAPACITY,
  onOpenCard,
  onClearFilters,
}: WorkloadViewProps) {
  const rows = useMemo(
    () => buildWorkload(cards, { capacity, assigneeName }),
    [cards, capacity, assigneeName],
  );
  const overloaded = rows.filter((row) => row.overloaded).length;
  const totalPoints = rows.reduce((sum, row) => sum + row.points, 0);

  if (rows.length === 0) {
    return (
      <div className="flex flex-1 items-center justify-center p-6">
        <EmptyState
          title="No workload to show"
          description={
            filtersActive
              ? "No open cards match these filters."
              : "Open cards assigned on this board will appear here."
          }
          action={
            filtersActive && onClearFilters ? (
              <Button variant="secondary" onClick={onClearFilters}>
                Clear filters
              </Button>
            ) : undefined
          }
        />
      </div>
    );
  }

  return (
    <div className="flex min-h-0 flex-1 flex-col p-4">
      <div className="mb-3 flex flex-wrap items-center gap-2">
        <p className="font-mono text-[10px] uppercase tracking-label text-slate-500">
          {formatNumber(rows.length)} assignee{rows.length === 1 ? "" : "s"} · {formatPoints(totalPoints)} points
        </p>
        {overloaded > 0 ? (
          <span
            role="status"
            className="rounded border border-red-800 bg-red-950/30 px-2 py-0.5 font-mono text-[10px] uppercase tracking-wide text-red-300"
          >
            {formatNumber(overloaded)} over capacity
          </span>
        ) : (
          <span className="font-mono text-[10px] uppercase tracking-wide text-slate-600">within capacity</span>
        )}
      </div>
      <div className="min-h-0 flex-1 border-x border-t border-slate-800">
        <VirtualList
          items={rows}
          getKey={(row) => row.id}
          estimateSize={92}
          overscan={6}
          className="h-full"
          renderItem={(row) => <WorkloadRowView row={row} onOpenCard={onOpenCard} />}
        />
      </div>
      {rows.some((row) => row.id === UNASSIGNED_WORKLOAD) ? (
        <p className="mt-2 text-[10px] text-slate-500">Unassigned cards are grouped last, not attributed to anyone.</p>
      ) : null}
    </div>
  );
}
