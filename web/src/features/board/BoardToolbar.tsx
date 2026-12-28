import { ReactNode, useRef, useEffect } from "react";
import { Button } from "@/components/ui/Button";
import { SearchInput } from "@/components/ui/SearchInput";
import { Select } from "@/components/ui/Select";
import { cn } from "@/components/ui/cn";
import { usePanelFocus } from "@/lib/usePanelFocus";
import { useEscapeKey } from "@/lib/useEscapeKey";
import { formatNumber, formatPercent, formatUnit } from "@/lib/format";
import { BoardFilters, UNASSIGNED, countActiveFilters, emptyFilters, toggleValue } from "./boardFilters";
import { BOARD_VIEW_LABELS, BoardViewMode } from "./boardViews";
import { AssigneePicker } from "./AssigneePicker";
import { SWIMLANE_OPTIONS, SwimlaneGroup } from "./swimlanes";
import { AGING_WARN_OPTIONS } from "./aging";
import { WIP_WARN_OPTIONS } from "./wipWarnings";

export interface BoardToolbarProps {
  title: string;
  createLabel: string;
  onCreateTask: () => void;
  filters: BoardFilters;
  onChangeFilters: (filters: BoardFilters) => void;
  typeOptions: Array<{ key: string; name: string }>;
  priorityOptions: string[];
  assigneeOptions: Array<{ id: string; name: string }>;
  componentOptions: Array<{ id: string; name: string }>;
  fixVersionOptions: Array<{ id: string; name: string }>;
  tagOptions: string[];
  milestoneOptions: Array<{ id: string; name: string }>;
  panelOpen: boolean;
  onTogglePanel: () => void;
  /** Saved-view switcher; owned by the board page so it can sync URL state. */
  viewsMenu: ReactNode;
  /** Quick apply/remove strip for the same presets. */
  presetsBar?: ReactNode;
  views: BoardViewMode[];
  activeView: BoardViewMode;
  onChangeView: (view: BoardViewMode) => void;
  swimlaneBy: SwimlaneGroup;
  onChangeSwimlane: (group: SwimlaneGroup) => void;
  agingWarnHours: number;
  onAgingWarnHoursChange: (hours: number) => void;
  wipWarnRatio: number;
  onWipWarnRatioChange: (ratio: number) => void;
  swimlanesEnabled?: boolean;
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

function ViewIcon({ mode }: { mode: BoardViewMode }) {
  if (mode === "calendar") {
    return (
      <svg viewBox="0 0 20 20" fill="none" stroke="currentColor" strokeWidth="1.5" className="h-4 w-4" aria-hidden="true">
        <rect x="3.5" y="4.5" width="13" height="12" rx="1.5" />
        <path d="M3.5 8h13M7 3v3M13 3v3" strokeLinecap="round" />
      </svg>
    );
  }
  if (mode === "list") {
    return (
      <svg viewBox="0 0 20 20" fill="none" stroke="currentColor" strokeWidth="1.5" className="h-4 w-4" aria-hidden="true">
        <path d="M4 5.5h12M4 10h12M4 14.5h12" strokeLinecap="round" />
      </svg>
    );
  }
  if (mode === "workload") {
    return (
      <svg viewBox="0 0 20 20" fill="none" stroke="currentColor" strokeWidth="1.5" className="h-4 w-4" aria-hidden="true">
        <circle cx="7" cy="6.5" r="2.2" />
        <path d="M3.5 15c0-2.2 1.6-3.6 3.5-3.6s3.5 1.4 3.5 3.6" strokeLinecap="round" />
        <path d="M12.5 8h4M12.5 11h4M12.5 14h2.5" strokeLinecap="round" />
      </svg>
    );
  }
  return (
    <svg viewBox="0 0 20 20" fill="none" stroke="currentColor" strokeWidth="1.5" className="h-4 w-4" aria-hidden="true">
      <rect x="3" y="4" width="4" height="12" rx="1" />
      <rect x="8" y="4" width="4" height="8" rx="1" />
      <rect x="13" y="4" width="4" height="10" rx="1" />
    </svg>
  );
}

export function BoardToolbar({
  title,
  createLabel,
  onCreateTask,
  filters,
  onChangeFilters,
  typeOptions,
  priorityOptions,
  assigneeOptions,
  componentOptions,
  fixVersionOptions,
  tagOptions,
  milestoneOptions,
  panelOpen,
  onTogglePanel,
  viewsMenu,
  presetsBar,
  views,
  activeView,
  onChangeView,
  swimlaneBy,
  onChangeSwimlane,
  agingWarnHours,
  onAgingWarnHoursChange,
  wipWarnRatio,
  onWipWarnRatioChange,
  swimlanesEnabled = true,
}: BoardToolbarProps) {
  const activeCount = countActiveFilters(filters);
  const filtersButtonRef = useRef<HTMLButtonElement>(null);
  const filterPanelRef = useRef<HTMLDivElement>(null);
  usePanelFocus(panelOpen, filterPanelRef, filtersButtonRef);
  // Same contract as the Columns/Views popovers: Escape closes from anywhere.
  useEscapeKey(panelOpen, onTogglePanel);

  // ...and a click outside dismisses it, except on the trigger (which toggles).
  useEffect(() => {
    if (!panelOpen) return;
    const onPointerDown = (event: MouseEvent | TouchEvent) => {
      const target = event.target as Node;
      if (filterPanelRef.current?.contains(target) || filtersButtonRef.current?.contains(target)) return;
      onTogglePanel();
    };
    document.addEventListener("mousedown", onPointerDown);
    document.addEventListener("touchstart", onPointerDown);
    return () => {
      document.removeEventListener("mousedown", onPointerDown);
      document.removeEventListener("touchstart", onPointerDown);
    };
  }, [panelOpen, onTogglePanel]);

  return (
    <>
      <div className="flex flex-wrap items-center gap-2 border-b border-slate-800 bg-slate-950 px-3 py-2.5 md:px-4">
        <h1 className="min-w-0 truncate text-sm font-bold uppercase tracking-[0.12em] text-slate-200">{title}</h1>
        <div
          role="group"
          aria-label="Board view"
          className="inline-flex items-center gap-0.5 rounded-md border border-slate-800 bg-slate-900 p-0.5"
        >
          {views.map((view) => (
            <button
              key={view}
              type="button"
              aria-pressed={activeView === view}
              onClick={() => onChangeView(view)}
              className={cn(
                "inline-flex h-7 items-center gap-1 rounded px-2 text-xs transition-colors",
                "focus:outline-none focus-visible:ring-2 focus-visible:ring-indigo-500",
                activeView === view
                  ? "bg-slate-800 text-indigo-300"
                  : "text-slate-400 hover:text-slate-200",
              )}
            >
              <ViewIcon mode={view} />
              <span className="sr-only sm:not-sr-only">{BOARD_VIEW_LABELS[view]}</span>
            </button>
          ))}
        </div>
        <div className="ml-auto flex flex-wrap items-center gap-2">
          <SearchInput
            value={filters.text}
            onChange={(text) => onChangeFilters({ ...filters, text })}
            placeholder="Search cards..."
            className="w-full sm:w-56"
            aria-label="Search cards"
          />
          {activeView === "kanban" && swimlanesEnabled ? (
            <Select
              aria-label="Swimlanes"
              value={swimlaneBy}
              onChange={(event) => onChangeSwimlane(event.target.value as SwimlaneGroup)}
              className="h-8 w-40"
            >
              {SWIMLANE_OPTIONS.map((option) => (
                <option key={option.value} value={option.value}>
                  {option.label}
                </option>
              ))}
            </Select>
          ) : null}
          <Button
            ref={filtersButtonRef}
            variant={panelOpen ? "secondary" : "outline"}
            onClick={onTogglePanel}
            aria-expanded={panelOpen}
            aria-controls="board-filter-panel"
            aria-keyshortcuts="f"
            title="Filters (f)"
          >
            Filters
            {activeCount > 0 ? (
              <span className="rounded-full bg-indigo-600 px-1.5 text-[10px] text-white">{formatNumber(activeCount)}</span>
            ) : null}
          </Button>
          {viewsMenu}
          <Button onClick={onCreateTask}>{createLabel}</Button>
        </div>
      </div>

      {presetsBar}

      {panelOpen ? (
        <div
          id="board-filter-panel"
          ref={filterPanelRef}
          tabIndex={-1}
          className="max-h-[32vh] space-y-3 overflow-y-auto border-b border-slate-800 bg-slate-900/50 px-4 py-3 outline-none md:max-h-none"
        >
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

            <FilterGroup label="Status">
              <FilterChip
                active={filters.cancelled === "exclude"}
                onClick={() =>
                  onChangeFilters({ ...filters, cancelled: filters.cancelled === "exclude" ? "any" : "exclude" })
                }
              >
                Active only
              </FilterChip>
              <FilterChip
                active={filters.cancelled === "only"}
                onClick={() =>
                  onChangeFilters({ ...filters, cancelled: filters.cancelled === "only" ? "any" : "only" })
                }
              >
                Cancelled
              </FilterChip>
            </FilterGroup>

            <FilterGroup label="Alerts">
              <label className="flex items-center gap-1 text-[11px] text-slate-400">
                Aging warns at
                <Select
                  aria-label="Aging warning threshold"
                  value={String(agingWarnHours)}
                  onChange={(event) => onAgingWarnHoursChange(Number(event.target.value))}
                  className="h-7 w-20"
                >
                  {AGING_WARN_OPTIONS.map((hours) => (
                    <option key={hours} value={hours}>
                      {formatUnit(hours, "hour")}
                    </option>
                  ))}
                </Select>
              </label>
              <label className="flex items-center gap-1 text-[11px] text-slate-400">
                WIP warns at
                <Select
                  aria-label="WIP warning threshold"
                  value={String(Math.round(wipWarnRatio * 100))}
                  onChange={(event) => onWipWarnRatioChange(Number(event.target.value) / 100)}
                  className="h-7 w-20"
                >
                  {WIP_WARN_OPTIONS.map((ratio) => (
                    <option key={ratio} value={Math.round(ratio * 100)}>
                      {formatPercent(Math.round(ratio * 100))}
                    </option>
                  ))}
                </Select>
              </label>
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
              <AssigneePicker
                open={panelOpen}
                selectedIds={filters.assigneeIds}
                onToggle={(identityId) =>
                  onChangeFilters({
                    ...filters,
                    assigneeIds: toggleValue(filters.assigneeIds, identityId),
                  })
                }
              />
            </FilterGroup>

            <FilterGroup label="Component">
              {componentOptions.length === 0 ? (
                <EmptyOptions />
              ) : (
                componentOptions.map((component) => (
                  <FilterChip
                    key={component.id}
                    active={filters.componentIds.includes(component.id)}
                    onClick={() =>
                      onChangeFilters({ ...filters, componentIds: toggleValue(filters.componentIds, component.id) })
                    }
                  >
                    {component.name}
                  </FilterChip>
                ))
              )}
            </FilterGroup>

            <FilterGroup label="Fix version">
              {fixVersionOptions.length === 0 ? (
                <EmptyOptions />
              ) : (
                fixVersionOptions.map((version) => (
                  <FilterChip
                    key={version.id}
                    active={filters.fixVersionIds.includes(version.id)}
                    onClick={() =>
                      onChangeFilters({ ...filters, fixVersionIds: toggleValue(filters.fixVersionIds, version.id) })
                    }
                  >
                    {version.name}
                  </FilterChip>
                ))
              )}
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

            <FilterGroup label="Milestone">
              {milestoneOptions.length === 0 ? (
                <EmptyOptions />
              ) : (
                milestoneOptions.map((milestone) => (
                  <FilterChip
                    key={milestone.id}
                    active={(filters.milestoneIds ?? []).includes(milestone.id)}
                    onClick={() =>
                      onChangeFilters({
                        ...filters,
                        milestoneIds: toggleValue(filters.milestoneIds ?? [], milestone.id),
                      })
                    }
                  >
                    {milestone.name}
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
