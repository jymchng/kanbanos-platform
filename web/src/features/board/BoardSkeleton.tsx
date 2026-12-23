import { Skeleton } from "@/components/ui/Skeleton";
import { cn } from "@/components/ui/cn";
import { BOARD_COLUMN_WIDTH_CLASS } from "./BoardColumn";

/**
 * Height of one placeholder card. It matches the board's virtualized
 * `estimateSize` (104) so the column does not jump when real cards replace
 * the skeleton.
 */
export const BOARD_CARD_SKELETON_HEIGHT = 104;

export interface BoardCardSkeletonProps {
  className?: string;
}

/** Placeholder shaped like a BoardCard: header row, two title lines, footer. */
export function BoardCardSkeleton({ className }: BoardCardSkeletonProps) {
  return (
    <div
      data-testid="board-card-skeleton"
      aria-hidden="true"
      style={{ height: BOARD_CARD_SKELETON_HEIGHT }}
      className={cn("rounded border border-slate-800 bg-slate-900 p-3 shadow-sm", className)}
    >
      <div className="flex items-start justify-between gap-2 border-b border-dotted border-slate-700 pb-1.5">
        <Skeleton className="h-2.5 w-8" />
        <div className="flex flex-wrap items-center justify-end gap-1">
          <Skeleton className="h-4 w-10" />
          <Skeleton className="h-4 w-12" />
        </div>
      </div>
      <Skeleton className="mt-2 h-4 w-11/12" />
      <Skeleton className="mt-1.5 h-4 w-2/3" />
      <div className="mt-3 flex items-center justify-between">
        <div className="flex -space-x-1.5">
          <Skeleton className="h-5 w-5 rounded-full" />
          <Skeleton className="h-5 w-5 rounded-full" />
        </div>
        <Skeleton className="h-3 w-12" />
      </div>
    </div>
  );
}

export interface BoardColumnSkeletonProps {
  cards?: number;
}

/** Placeholder shaped like a BoardColumn shell and header. */
export function BoardColumnSkeleton({ cards = 4 }: BoardColumnSkeletonProps) {
  return (
    <section
      data-testid="board-column-skeleton"
      aria-hidden="true"
      className={cn(
        "flex h-full flex-col rounded border border-slate-800 bg-slate-900/40",
        BOARD_COLUMN_WIDTH_CLASS,
      )}
    >
      <div className="flex items-center gap-2 border-b border-slate-800 bg-slate-950/40 px-3 py-2">
        <Skeleton className="h-2 w-2 shrink-0" />
        <Skeleton className="h-2.5 w-20" />
        <Skeleton className="h-2.5 w-4" />
      </div>
      <div className="min-h-0 flex-1 space-y-2 overflow-hidden p-2">
        {Array.from({ length: cards }).map((_, index) => (
          <BoardCardSkeleton key={index} />
        ))}
      </div>
    </section>
  );
}

export interface BoardSkeletonProps {
  columns?: number;
  cardsPerColumn?: number;
}

/** Loading state for the kanban view, sized like the real board. */
export function BoardSkeleton({ columns = 4, cardsPerColumn = 4 }: BoardSkeletonProps) {
  return (
    <div className="min-h-0 flex-1" role="status" aria-busy="true" aria-label="Loading board">
      <span className="sr-only">Loading board…</span>
      <div className="h-full overflow-x-auto p-4">
        <div className="flex h-full min-w-max gap-4 print:h-auto print:min-w-0 print:flex-wrap">
          {Array.from({ length: columns }).map((_, index) => (
            <BoardColumnSkeleton key={index} cards={cardsPerColumn} />
          ))}
        </div>
      </div>
    </div>
  );
}
