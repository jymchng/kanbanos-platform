// Quick preset strip above the board: one click applies a saved filter set,
// the small × removes one of the caller's own presets. Shared presets are
// read-only, so they never show the remove affordance.

import { Badge } from "@/components/ui/Badge";
import { formatNumber } from "@/lib/format";
import { BoardViewOption } from "./useBoardSavedViews";

export interface FilterPresetsProps {
  views: BoardViewOption[];
  activeViewId: string | null;
  onApply: (view: BoardViewOption) => void;
  onRemove: (view: BoardViewOption) => void;
  /** Keep the toolbar usable on narrow boards; the picker still has all views. */
  max?: number;
}

export function visiblePresets(views: BoardViewOption[], max: number): BoardViewOption[] {
  return max > 0 ? views.slice(0, max) : [...views];
}

export function FilterPresets({ views, activeViewId, onApply, onRemove, max = 8 }: FilterPresetsProps) {
  if (views.length === 0) return null;
  const shown = visiblePresets(views, max);
  const hidden = views.length - shown.length;

  return (
    <div
      role="group"
      aria-label="Quick filter presets"
      className="flex flex-wrap items-center gap-1.5 border-b border-slate-800 bg-slate-950/70 px-3 py-1.5 md:px-4"
    >
      <span className="mr-0.5 text-[10px] font-semibold uppercase tracking-wide text-slate-500">Presets</span>
      {shown.map((view) => {
        const active = view.id === activeViewId;
        return (
          <span
            key={view.id}
            className={
              "inline-flex items-center overflow-hidden rounded-full border text-[11px] transition-colors " +
              (active
                ? "border-indigo-500 bg-indigo-500/20 text-indigo-200"
                : "border-slate-700 bg-slate-900 text-slate-400 hover:border-slate-600 hover:text-slate-200")
            }
          >
            <button
              type="button"
              aria-pressed={active}
              onClick={() => onApply(view)}
              title={`Apply preset ${view.name}`}
              className="inline-flex items-center gap-1 px-2 py-0.5 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-indigo-500"
            >
              <span className="max-w-[9rem] truncate">{view.name}</span>
              {!view.isOwn ? <Badge variant="slate">Shared</Badge> : null}
            </button>
            {view.isOwn ? (
              <button
                type="button"
                aria-label={`Remove preset ${view.name}`}
                title={`Remove preset ${view.name}`}
                onClick={() => onRemove(view)}
                className="border-l border-slate-700/70 px-1.5 py-0.5 text-slate-500 hover:bg-red-500/20 hover:text-red-300 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-red-500"
              >
                ×
              </button>
            ) : null}
          </span>
        );
      })}
      {hidden > 0 ? <span className="text-[11px] text-slate-500">+{formatNumber(hidden)} more in Views</span> : null}
    </div>
  );
}
