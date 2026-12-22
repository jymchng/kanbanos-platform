import { Button } from "@/components/ui/Button";
import { cn } from "@/components/ui/cn";
import type { ActionHistoryEntry } from "./actionHistory";

export interface ActionHistoryPanelProps {
  entries: ActionHistoryEntry[];
  onClear: () => void;
}

/** Compact list of the board's recent reversible actions. */
export function ActionHistoryPanel({ entries, onClear }: ActionHistoryPanelProps) {
  if (entries.length === 0) return null;
  return (
    <details className="border-b border-slate-800 bg-slate-950/60 px-3 py-1.5 md:px-4">
      <summary className="cursor-pointer font-mono text-[10px] uppercase tracking-label text-slate-500">
        History ({entries.length}) · ⌘Z / Ctrl Z
      </summary>
      <ul aria-label="Action history" className="mt-1 max-h-40 overflow-y-auto">
        {entries.map((entry) => (
          <li key={entry.id} className="flex items-baseline gap-2 py-0.5 text-[11px]">
            <time className="font-mono text-slate-500" dateTime={new Date(entry.at).toISOString()}>
              {new Date(entry.at).toLocaleTimeString()}
            </time>
            <span className="min-w-0 flex-1 truncate text-slate-300">{entry.label}</span>
            {entry.conflicts > 0 ? (
              <span className={cn("rounded border border-amber-800 bg-amber-950/30 px-1 text-[10px] text-amber-300")}>
                {entry.conflicts} conflict{entry.conflicts === 1 ? "" : "s"}
              </span>
            ) : null}
          </li>
        ))}
      </ul>
      <div className="mt-1 flex justify-end">
        <Button size="sm" variant="ghost" onClick={onClear}>
          Clear history
        </Button>
      </div>
    </details>
  );
}
