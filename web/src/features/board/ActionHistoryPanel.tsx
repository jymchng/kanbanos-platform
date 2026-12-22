import { useMemo, useState } from "react";
import { Button } from "@/components/ui/Button";
import { Input } from "@/components/ui/Input";
import { Select } from "@/components/ui/Select";
import { cn } from "@/components/ui/cn";
import {
  ActionHistoryEntry,
  HistoryConflictFilter,
  HistoryKindFilter,
  emptyHistoryFilters,
  filterActionHistory,
} from "./actionHistory";

export interface ActionHistoryPanelProps {
  entries: ActionHistoryEntry[];
  onClear: () => void;
  /** Opens the affected card; the id comes from history, not the rendered board. */
  onOpenCard: (cardId: string) => void;
}

/** Compact, filterable list of the board's recent reversible actions. */
export function ActionHistoryPanel({ entries, onClear, onOpenCard }: ActionHistoryPanelProps) {
  const [filters, setFilters] = useState(emptyHistoryFilters);
  const filtered = useMemo(() => filterActionHistory(entries, filters), [entries, filters]);
  if (entries.length === 0) return null;

  return (
    <details data-tour="undo-redo" className="border-b border-slate-800 bg-slate-950/60 px-3 py-1.5 md:px-4">
      <summary className="cursor-pointer font-mono text-[10px] uppercase tracking-label text-slate-500">
        History ({filtered.length}/{entries.length}) · ⌘Z / Ctrl Z
      </summary>

      <div className="mt-2 flex flex-wrap items-end gap-2">
        <label className="flex flex-col gap-0.5 font-mono text-[10px] uppercase tracking-wide text-slate-500">
          Kind
          <Select
            aria-label="Filter history by kind"
            className="w-28"
            value={filters.kind}
            onChange={(event) =>
              setFilters((current) => ({ ...current, kind: event.target.value as HistoryKindFilter }))
            }
          >
            <option value="all">All</option>
            <option value="bulk">Bulk</option>
            <option value="inline">Inline</option>
          </Select>
        </label>
        <label className="flex flex-col gap-0.5 font-mono text-[10px] uppercase tracking-wide text-slate-500">
          Conflicts
          <Select
            aria-label="Filter history by conflicts"
            className="w-32"
            value={filters.conflicts}
            onChange={(event) =>
              setFilters((current) => ({
                ...current,
                conflicts: event.target.value as HistoryConflictFilter,
              }))
            }
          >
            <option value="all">All</option>
            <option value="with">With conflicts</option>
            <option value="without">No conflicts</option>
          </Select>
        </label>
        <label className="flex min-w-40 flex-1 flex-col gap-0.5 font-mono text-[10px] uppercase tracking-wide text-slate-500">
          Search
          <Input
            aria-label="Search history"
            placeholder="Action, card number or id…"
            value={filters.text}
            onChange={(event) => setFilters((current) => ({ ...current, text: event.target.value }))}
          />
        </label>
        <Button size="sm" variant="ghost" onClick={() => setFilters(emptyHistoryFilters())}>
          Clear filters
        </Button>
      </div>

      {filtered.length === 0 ? (
        <p className="mt-2 text-[11px] text-slate-500">No history entries match these filters.</p>
      ) : (
        <ul aria-label="Action history" className="mt-2 max-h-40 overflow-y-auto">
          {filtered.map((entry) => (
            <li key={entry.id} className="flex flex-wrap items-baseline gap-2 py-0.5 text-[11px]">
              <time className="font-mono text-slate-500" dateTime={new Date(entry.at).toISOString()}>
                {new Date(entry.at).toLocaleTimeString()}
              </time>
              <span className="min-w-0 flex-1 truncate text-slate-300">{entry.label}</span>
              {entry.cards.map((card) => (
                <button
                  key={card.id}
                  type="button"
                  onClick={() => onOpenCard(card.id)}
                  aria-label={`Open card #${card.number}`}
                  title={card.title}
                  className="rounded border border-slate-700 px-1 font-mono text-[10px] text-slate-400 transition-colors hover:border-indigo-600 hover:text-indigo-300 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-indigo-500"
                >
                  #{card.number}
                </button>
              ))}
              {entry.conflicts > 0 ? (
                <span className={cn("rounded border border-amber-800 bg-amber-950/30 px-1 text-[10px] text-amber-300")}>
                  {entry.conflicts} conflict{entry.conflicts === 1 ? "" : "s"}
                </span>
              ) : null}
            </li>
          ))}
        </ul>
      )}
      <div className="mt-1 flex justify-end">
        <Button size="sm" variant="ghost" onClick={onClear}>
          Clear history
        </Button>
      </div>
    </details>
  );
}
