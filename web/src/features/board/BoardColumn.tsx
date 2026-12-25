import { DragEvent, ReactNode, useEffect, useRef } from "react";
import { ColumnWithCards } from "@/lib/api";
import { cn } from "@/components/ui/cn";
import { formatNumber } from "@/lib/format";
import { DEFAULT_WIP_THRESHOLDS, WipThresholds, wipLabel, wipState } from "./wipWarnings";

/** Shared with the loading skeleton so the board never changes width when data arrives. */
export const BOARD_COLUMN_WIDTH_CLASS = "w-[min(17rem,85vw)] shrink-0 sm:w-72 print:w-full";

export interface ColumnSelection {
  selected: number;
  total: number;
  onToggleAll: () => void;
}

export interface BoardColumnProps {
  column: ColumnWithCards;
  selection?: ColumnSelection;
  dragOver: boolean;
  onDragOver: (event: DragEvent<HTMLElement>, column: ColumnWithCards) => void;
  onDragLeave: (event: DragEvent<HTMLElement>) => void;
  onDrop: (column: ColumnWithCards) => void;
  children: ReactNode;
  wipThresholds?: WipThresholds;
  /** The snapshot left cards out, so the header also shows the full count. */
  truncated?: boolean;
}

function SelectAllCheckbox({ selection }: { selection: ColumnSelection }) {
  const ref = useRef<HTMLInputElement>(null);
  const all = selection.total > 0 && selection.selected === selection.total;
  const some = selection.selected > 0 && !all;
  useEffect(() => {
    if (ref.current) ref.current.indeterminate = some;
  }, [some]);
  return (
    <label className="flex h-6 w-6 shrink-0 items-center justify-center">
      <input
        ref={ref}
        type="checkbox"
        checked={all}
        onChange={selection.onToggleAll}
        aria-label={all ? "Deselect all cards in column" : "Select all cards in column"}
        className="h-3 w-3 rounded border-slate-600 bg-slate-900 text-indigo-500 focus:ring-indigo-500"
      />
    </label>
  );
}

export function BoardColumn({
  column,
  selection,
  dragOver,
  onDragOver,
  onDragLeave,
  onDrop,
  children,
  wipThresholds = DEFAULT_WIP_THRESHOLDS,
  truncated = false,
}: BoardColumnProps) {
  const wip = wipState(column.wip_usage, column.wip_limit, wipThresholds);
  return (
    <section
      aria-label={`${column.column.label} column, ${formatNumber(column.cards.length)} cards${
        wip === "breach" ? ", WIP limit breached" : wip === "warning" ? ", near WIP limit" : ""
      }`}
      onDragOver={(event) => onDragOver(event, column)}
      onDragLeave={onDragLeave}
      onDrop={(event) => {
        event.preventDefault();
        onDrop(column);
      }}
      className={cn(
        "flex h-full flex-col rounded border bg-slate-900/40 transition-colors print:h-auto",
        BOARD_COLUMN_WIDTH_CLASS,
        dragOver
          ? "border-indigo-500 bg-indigo-500/5"
          : wip === "breach"
            ? "border-red-700"
            : wip === "warning"
              ? "border-amber-700"
              : "border-slate-800",
      )}
    >
      <div className="flex items-center gap-2 border-b border-slate-800 bg-slate-950/40 px-3 py-2">
        <span
          aria-hidden="true"
          className="h-2 w-2 shrink-0 border border-slate-950"
          style={column.column.color ? { backgroundColor: column.column.color } : undefined}
        />
        <span className="truncate font-mono text-[10px] font-bold uppercase tracking-label text-slate-400">
          {column.column.label}
        </span>
        <span
          title={truncated ? "Cards shown / cards in this column" : undefined}
          className="whitespace-nowrap font-mono text-[10px] tabular-nums text-slate-500"
        >
          {truncated ? `${formatNumber(column.cards.length)}/${formatNumber(column.card_count)}` : formatNumber(column.cards.length)}
        </span>
        {selection ? <SelectAllCheckbox selection={selection} /> : null}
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
              "ml-auto rounded-sm border px-1.5 py-0.5 font-mono text-[9px] font-bold uppercase tracking-wide",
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
      <div className="min-h-0 flex-1 p-2">
        {column.cards.length === 0 ? (
          <p className="px-1 py-3 text-center text-xs text-slate-600">Drop cards here</p>
        ) : (
          children
        )}
      </div>
    </section>
  );
}
