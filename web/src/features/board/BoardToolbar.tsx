import { ReactNode } from "react";
import { Badge } from "@/components/ui/Badge";
import { Button } from "@/components/ui/Button";
import { Input } from "@/components/ui/Input";
import { BoardFilters, UNASSIGNED, countActiveFilters, emptyFilters, toggleValue } from "./boardFilters";

export interface BoardToolbarProps {
  title: string;
  cardCount: number;
  totalCount: number;
  createLabel: string;
  onCreateTask: () => void;
  filters: BoardFilters;
  onChangeFilters: (filters: BoardFilters) => void;
  typeOptions: Array<{ key: string; name: string }>;
  priorityOptions: string[];
  assigneeOptions: Array<{ id: string; name: string }>;
  tagOptions: string[];
  panelOpen: boolean;
  onTogglePanel: () => void;
  /** Saved-view switcher; owned by the board page so it can sync URL state. */
  viewsMenu: ReactNode;
}

function FilterChip({
  active,
  onClick,
  children,
}: {
  active: boolean;
  onClick: () => void;
  children: ReactNode;
}) {
  return (
    <button
      type="button"
      aria-pressed={active}
      onClick={onClick}
      className={
        "rounded-full border px-2 py-0.5 text-[11px] transition-colors focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-indigo-500 " +
        (active
          ? "border-indigo-500 bg-indigo-500/20 text-indigo-200"
          : "border-slate-700 bg-slate-900 text-slate-400 hover:border-slate-600 hover:text-slate-200")
      }
    >
      {children}
    </button>
  );
}

function FilterGroup({ label, children }: { label: string; children: ReactNode }) {
  return (
    <div>
      <p className="mb-1.5 text-[10px] font-semibold uppercase tracking-wide text-slate-500">{label}</p>
      <div className="flex flex-wrap gap-1.5">{children}</div>
    </div>
  );
}

function EmptyOptions() {
  return <span className="text-[11px] text-slate-600">None on this board</span>;
}

export function BoardToolbar({
  title,
  cardCount,
  totalCount,
  createLabel,
  onCreateTask,
  filters,
  onChangeFilters,
  typeOptions,
  priorityOptions,
  assigneeOptions,
  tagOptions,
  panelOpen,
  onTogglePanel,
  viewsMenu,
}: BoardToolbarProps) {
  const activeCount = countActiveFilters(filters);

  return (
    <>
      <div className="flex flex-wrap items-center gap-2 border-b border-slate-800 bg-slate-950 px-3 py-2.5 md:px-4">
        <h1 className="min-w-0 truncate text-sm font-bold uppercase tracking-[0.12em] text-slate-200">{title}</h1>
        <Badge variant="slate">
          {cardCount === totalCount ? totalCount : `${cardCount} / ${totalCount}`}{" "}
          {totalCount === 1 ? "card" : "cards"}
        </Badge>
        <div className="ml-auto flex flex-wrap items-center gap-2">
          <Input
            value={filters.text}
            onChange={(event) => onChangeFilters({ ...filters, text: event.target.value })}
            placeholder="Search cards..."
            className="w-full sm:w-56"
            aria-label="Search cards"
          />
          <Button
            variant={panelOpen ? "secondary" : "outline"}
            onClick={onTogglePanel}
            aria-expanded={panelOpen}
            aria-controls="board-filter-panel"
          >
            Filters
            {activeCount > 0 ? (
              <span className="rounded-full bg-indigo-600 px-1.5 text-[10px] text-white">{activeCount}</span>
            ) : null}
          </Button>
          {viewsMenu}
          <Button onClick={onCreateTask}>{createLabel}</Button>
        </div>
      </div>

      {panelOpen ? (
        <div id="board-filter-panel" className="space-y-3 border-b border-slate-800 bg-slate-900/50 px-4 py-3">
          <div className="grid gap-3 sm:grid-cols-2 xl:grid-cols-4">
            <FilterGroup label="Type">
              {typeOptions.length === 0 ? (
                <EmptyOptions />
              ) : (
                typeOptions.map((type) => (
                  <FilterChip
                    key={type.key}
                    active={filters.typeKeys.includes(type.key)}
                    onClick={() =>
                      onChangeFilters({ ...filters, typeKeys: toggleValue(filters.typeKeys, type.key) })
                    }
                  >
                    {type.name}
                  </FilterChip>
                ))
              )}
            </FilterGroup>

            <FilterGroup label="Priority">
              {priorityOptions.map((priority) => (
                <FilterChip
                  key={priority}
                  active={filters.priorities.includes(priority)}
                  onClick={() =>
                    onChangeFilters({ ...filters, priorities: toggleValue(filters.priorities, priority) })
                  }
                >
                  {priority}
                </FilterChip>
              ))}
            </FilterGroup>

            <FilterGroup label="Assignee">
              <FilterChip
                active={filters.assigneeIds.includes(UNASSIGNED)}
                onClick={() =>
                  onChangeFilters({ ...filters, assigneeIds: toggleValue(filters.assigneeIds, UNASSIGNED) })
                }
              >
                Unassigned
              </FilterChip>
              {assigneeOptions.map((assignee) => (
                <FilterChip
                  key={assignee.id}
                  active={filters.assigneeIds.includes(assignee.id)}
                  onClick={() =>
                    onChangeFilters({
                      ...filters,
                      assigneeIds: toggleValue(filters.assigneeIds, assignee.id),
                    })
                  }
                >
                  {assignee.name}
                </FilterChip>
              ))}
            </FilterGroup>

            <FilterGroup label="Tag">
              {tagOptions.length === 0 ? (
                <EmptyOptions />
              ) : (
                tagOptions.map((tag) => (
                  <FilterChip
                    key={tag}
                    active={filters.tags.includes(tag)}
                    onClick={() => onChangeFilters({ ...filters, tags: toggleValue(filters.tags, tag) })}
                  >
                    {tag}
                  </FilterChip>
                ))
              )}
            </FilterGroup>
          </div>

          <div className="flex flex-wrap items-center gap-2 border-t border-slate-800 pt-3">
            <Button size="sm" variant="ghost" onClick={() => onChangeFilters(emptyFilters())} disabled={activeCount === 0}>
              Clear filters
            </Button>
            <span className="text-[11px] text-slate-500">Save the current filters from the Views menu to reuse them.</span>
          </div>
        </div>
      ) : null}
    </>
  );
}
