import { DragEvent, ReactNode, useEffect, useMemo, useState } from "react";
import type { Card, ColumnWithCards } from "@/lib/api";
import { cn } from "@/components/ui/cn";
import { formatNumber } from "@/lib/format";
import { BOARD_COLUMN_WIDTH_CLASS } from "./BoardColumn";
import { VirtualizedCardList } from "./VirtualizedCardList";
import { buildSwimlanes, readCollapsedLanes, SwimlaneGroup, writeCollapsedLanes } from "./swimlanes";
import { DEFAULT_WIP_THRESHOLDS, WipThresholds, wipLabel, wipState } from "./wipWarnings";

export interface SwimlaneBoardProps {
  columns: ColumnWithCards[];
  group: SwimlaneGroup;
  /** Persistence scope for collapsed lanes; omitted in unit tests. */
  boardId?: string;
  viewId?: string;
  assigneeName: (id: string) => string;
  selectedAssigneeIds: string[];
  selectedPriorities: string[];
  selectedTypeKeys: string[];
  itemKey: (card: Card) => string;
  renderCard: (card: Card) => ReactNode;
  dragOverColumn: string | null;
  onDragOver: (event: DragEvent<HTMLElement>, column: ColumnWithCards) => void;
  onDragLeave: (event: DragEvent<HTMLElement>) => void;
  onDrop: (column: ColumnWithCards) => void;
  wipThresholds?: WipThresholds;
}

function Chevron({ expanded }: { expanded: boolean }) {
  return (
    <svg
      viewBox="0 0 16 16"
      aria-hidden="true"
      className={cn("h-3 w-3 shrink-0 transition-transform", expanded ? "rotate-90" : "")}
      fill="none"
      stroke="currentColor"
      strokeWidth="1.5"
    >
      <path d="m6 3 5 5-5 5" strokeLinecap="round" strokeLinejoin="round" />
    </svg>
  );
}

/**
 * Jira-style swimlanes: one collapsible row per group, with the same workflow
 * columns and drop targets inside each row. Card lists stay virtualized per
 * lane/column, so a lane with hundreds of cards mounts only the visible ones.
 */
export function SwimlaneBoard({
  columns,
  group,
  boardId = "",
  viewId = "",
  assigneeName,
  selectedAssigneeIds,
  selectedPriorities,
  selectedTypeKeys,
  itemKey,
  renderCard,
  dragOverColumn,
  onDragOver,
  onDragLeave,
  onDrop,
  wipThresholds = DEFAULT_WIP_THRESHOLDS,
}: SwimlaneBoardProps) {
  const [collapsed, setCollapsed] = useState<Set<string>>(() =>
    readCollapsedLanes(boardId, viewId, group),
  );
  useEffect(() => {
    setCollapsed(readCollapsedLanes(boardId, viewId, group));
  }, [boardId, viewId, group]);
  const lanes = useMemo(
    () =>
      buildSwimlanes(columns, group, {
        assigneeName,
        selectedAssigneeIds,
        selectedPriorities,
        selectedTypeKeys,
      }),
    [columns, group, assigneeName, selectedAssigneeIds, selectedPriorities, selectedTypeKeys],
  );

  const toggle = (key: string) =>
    setCollapsed((current) => {
      const next = new Set(current);
      if (next.has(key)) next.delete(key);
      else next.add(key);
      writeCollapsedLanes(boardId, viewId, group, next);
      return next;
    });

  if (lanes.length === 0) {
    return <p className="p-6 text-center text-xs text-slate-500">No cards to group into swimlanes.</p>;
  }

  return (
    <div className="min-h-0 flex-1 overflow-auto p-3" data-testid="swimlane-board">
      <div className="min-w-max space-y-3 print:min-w-0">
        {lanes.map((lane) => {
          const expanded = !collapsed.has(lane.key);
          return (
            <section
              key={lane.key}
              aria-label={`${lane.label} swimlane`}
              className="rounded border border-slate-800 bg-slate-950/30"
            >
              <button
                type="button"
                aria-expanded={expanded}
                onClick={() => toggle(lane.key)}
                className="flex w-full items-center gap-2 px-3 py-2 text-left text-slate-300 hover:bg-slate-900/60"
              >
                <Chevron expanded={expanded} />
                <span className="truncate text-xs font-semibold uppercase tracking-wide">{lane.label}</span>
                <span className="rounded-sm border border-slate-700 bg-slate-900 px-1.5 py-0.5 font-mono text-[9px] tabular-nums text-slate-500">
                  {formatNumber(lane.total)}
                </span>
              </button>

              {expanded ? (
                lane.total === 0 ? (
                  <p className="border-t border-slate-800 px-3 py-3 text-xs text-slate-600">
                    No cards match the current filters in this lane.
                  </p>
                ) : (
                  <div className="flex gap-2 overflow-x-auto border-t border-slate-800 p-2">
                    {columns.map((column) => {
                      const cards = lane.cardsByColumn.get(column.column.key) ?? [];
                      const wip = wipState(column.wip_usage, column.wip_limit, wipThresholds);
                      return (
                        <section
                          key={column.column.key}
                          aria-label={`${lane.label} / ${column.column.label}${
                            wip === "breach" ? ", WIP limit breached" : wip === "warning" ? ", near WIP limit" : ""
                          }`}
                          onDragOver={(event) => onDragOver(event, column)}
                          onDragLeave={onDragLeave}
                          onDrop={(event) => {
                            event.preventDefault();
                            onDrop(column);
                          }}
                          className={cn(
                            "flex h-80 flex-col rounded border bg-slate-900/40 transition-colors",
                            BOARD_COLUMN_WIDTH_CLASS,
                            dragOverColumn === column.column.key
                              ? "border-indigo-500 bg-indigo-500/5"
                              : wip === "breach"
                                ? "border-red-700"
                                : wip === "warning"
                                  ? "border-amber-700"
                                  : "border-slate-800",
                          )}
                        >
                          <div className="flex items-center gap-2 border-b border-slate-800 bg-slate-950/40 px-2 py-1.5">
                            <span
                              aria-hidden="true"
                              className="h-1.5 w-1.5 shrink-0 border border-slate-950"
                              style={column.column.color ? { backgroundColor: column.column.color } : undefined}
                            />
                            <span className="truncate font-mono text-[9px] font-bold uppercase tracking-label text-slate-400">
                              {column.column.label}
                            </span>
                            <span className="font-mono text-[9px] tabular-nums text-slate-500">{formatNumber(cards.length)}</span>
                            {wip !== "none" ? (
                              <span
                                title={
                                  wip === "breach"
                                    ? "WIP limit exceeded"
                                    : wip === "warning"
                                      ? "Approaching the WIP limit"
                                      : undefined
                                }
                                className={cn(
                                  "ml-auto rounded-sm border px-1 py-0.5 font-mono text-[8px] font-bold uppercase tracking-wide",
                                  wip === "breach"
                                    ? "border-red-700 bg-red-950 text-red-300"
                                    : wip === "warning"
                                      ? "border-amber-700 bg-amber-950 text-amber-300"
                                      : "border-slate-700 bg-slate-900 text-slate-500",
                                )}
                              >
                                {wipLabel(column.wip_usage, column.wip_limit, wip)}
                              </span>
                            ) : null}
                          </div>
                          <div className="min-h-0 flex-1 p-1.5">
                            {cards.length === 0 ? (
                              <p className="px-1 py-3 text-center text-[10px] text-slate-600">No cards</p>
                            ) : (
                              <VirtualizedCardList
                                items={cards}
                                itemKey={itemKey}
                                renderItem={renderCard}
                                label={`${lane.label} ${column.column.label} cards`}
                                estimateSize={104}
                              />
                            )}
                          </div>
                        </section>
                      );
                    })}
                  </div>
                )
              ) : null}
            </section>
          );
        })}
      </div>
    </div>
  );
}
