import { DragEvent, ReactNode } from "react";
import { ColumnWithCards } from "@/lib/api";
import { cn } from "@/components/ui/cn";

export interface BoardColumnProps {
  column: ColumnWithCards;
  dragOver: boolean;
  onDragOver: (event: DragEvent<HTMLElement>, column: ColumnWithCards) => void;
  onDragLeave: (event: DragEvent<HTMLElement>) => void;
  onDrop: (column: ColumnWithCards) => void;
  children: ReactNode;
}

export function BoardColumn({ column, dragOver, onDragOver, onDragLeave, onDrop, children }: BoardColumnProps) {
  return (
    <section
      aria-label={`${column.column.label} column, ${column.cards.length} cards`}
      onDragOver={(event) => onDragOver(event, column)}
      onDragLeave={onDragLeave}
      onDrop={(event) => {
        event.preventDefault();
        onDrop(column);
      }}
      className={cn(
        "flex h-full w-72 flex-col rounded-lg border bg-slate-900/40 transition-colors",
        dragOver ? "border-indigo-500 bg-indigo-500/5" : "border-slate-800",
      )}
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
