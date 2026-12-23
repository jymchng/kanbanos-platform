import type { Card as CardData, ColumnWithCards } from "@/lib/api";
import { Badge, priorityVariant } from "@/components/ui/Badge";
import { Button } from "@/components/ui/Button";
import { EmptyState } from "@/components/ui/EmptyState";
import { cn } from "@/components/ui/cn";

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

function formatDate(iso?: string | null): string {
  if (!iso) return "";
  const date = new Date(iso);
  return Number.isNaN(date.getTime()) ? "" : date.toLocaleDateString();
}

function isOverdue(iso?: string | null): boolean {
  if (!iso) return false;
  const time = new Date(iso).getTime();
  return !Number.isNaN(time) && time < Date.now();
}

export interface BoardListViewProps {
  columns: ColumnWithCards[];
  assigneeNames: Map<string, string>;
  filtersActive: boolean;
  onOpenCard: (cardId: string) => void;
  onClearFilters: () => void;
}

/**
 * Flat list presentation of a board: one section per column, one row per card.
 * Rows are buttons, so Enter/Space open the task drawer like a click.
 */
export function BoardListView({
  columns,
  assigneeNames,
  filtersActive,
  onOpenCard,
  onClearFilters,
}: BoardListViewProps) {
  const total = columns.reduce((sum, column) => sum + column.cards.length, 0);

  if (total === 0) {
    return (
      <div className="p-6">
        <EmptyState
          title="No cards match"
          description={filtersActive ? "Adjust or clear the current filters." : "This board has no cards yet."}
          action={
            filtersActive ? (
              <Button size="sm" variant="outline" onClick={onClearFilters}>
                Clear filters
              </Button>
            ) : undefined
          }
        />
      </div>
    );
  }

  const renderRow = (card: CardData) => (
    <li key={card.id}>
      <button
        type="button"
        onClick={() => onOpenCard(card.id)}
        className="flex w-full flex-wrap items-center gap-x-3 gap-y-1 bg-slate-900/40 px-3 py-2 text-left transition-colors hover:bg-slate-800/60 focus:outline-none focus-visible:ring-2 focus-visible:ring-inset focus-visible:ring-indigo-500 sm:flex-nowrap"
      >
        <span className="w-10 shrink-0 text-[11px] text-slate-500">#{card.number}</span>
        <span dir="auto" className="min-w-0 flex-1 basis-full truncate text-sm text-slate-100 sm:basis-0">
          {card.title}
        </span>
        <span className="flex items-center gap-1">
          {card.priority ? <Badge variant={priorityVariant(card.priority)}>{card.priority}</Badge> : null}
          {(card.tags ?? []).slice(0, 2).map((tag) => (
            <Badge key={tag} variant="slate">
              {tag}
            </Badge>
          ))}
        </span>
        <span className="hidden w-24 shrink-0 text-[11px] text-slate-500 md:block">{card.state_key}</span>
        <span className="hidden w-24 shrink-0 items-center -space-x-1 sm:flex">
          {(card.assignee_ids ?? []).slice(0, 3).map((id) => (
            <span
              key={id}
              title={assigneeNames.get(id) ?? id}
              className="flex h-5 w-5 items-center justify-center rounded-full border border-slate-700 bg-slate-800 text-[9px] font-semibold text-slate-300"
            >
              {initialsOf(assigneeNames.get(id) ?? id)}
            </span>
          ))}
          {(card.assignee_ids ?? []).length === 0 ? (
            <span className="text-[11px] text-slate-600">Unassigned</span>
          ) : null}
        </span>
        <span
          className={cn(
            "w-20 shrink-0 text-right text-[11px]",
            isOverdue(card.due_date) ? "text-red-400" : "text-slate-500",
          )}
        >
          {isOverdue(card.due_date) ? "Overdue · " : ""}
          {formatDate(card.due_date) || "No due"}
        </span>
      </button>
    </li>
  );

  return (
    <div className="min-h-0 flex-1 overflow-y-auto p-3 sm:p-4">
      <div className="mx-auto max-w-5xl space-y-5">
        {columns.map((column) => (
          <section key={column.column.key} aria-label={`${column.column.label} column`}>
            <header className="mb-2 flex items-center gap-2">
              <span
                className="h-2.5 w-2.5 shrink-0 rounded-full bg-slate-600"
                style={column.column.color ? { backgroundColor: column.column.color } : undefined}
                aria-hidden="true"
              />
              <h2 className="text-xs font-semibold uppercase tracking-wide text-slate-400">
                {column.column.label}
              </h2>
              <Badge variant="slate">{column.cards.length}</Badge>
              {column.wip_limit !== null && column.wip_limit !== undefined ? (
                <span
                  className={cn(
                    "rounded border px-1.5 py-0.5 text-[10px] font-medium",
                    column.over_limit
                      ? "border-red-800 bg-red-500/20 text-red-300"
                      : "border-slate-700 bg-slate-800 text-slate-400",
                  )}
                >
                  WIP {column.wip_usage}/{column.wip_limit}
                </span>
              ) : null}
            </header>
            {column.cards.length === 0 ? (
              <p className="rounded-lg border border-dashed border-slate-800 px-3 py-3 text-xs text-slate-600">
                No matching cards in this column.
              </p>
            ) : (
              <ul className="divide-y divide-slate-800 overflow-hidden rounded-lg border border-slate-800">
                {column.cards.map(renderRow)}
              </ul>
            )}
          </section>
        ))}
      </div>
    </div>
  );
}
