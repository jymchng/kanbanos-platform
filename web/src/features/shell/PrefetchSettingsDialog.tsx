import { useEffect } from "react";
import { useQueryClient } from "@tanstack/react-query";
import { Button } from "@/components/ui/Button";
import { Dialog } from "@/components/ui/Dialog";
import { Input } from "@/components/ui/Input";
import { formatNumber } from "@/lib/format";
import { getPrefetchBudget } from "@/lib/prefetchBudget";
import { usePrefetchTelemetry } from "@/lib/usePrefetchTelemetry";
import {
  PREFETCH_BUDGET_MAX,
  PREFETCH_BUDGET_MIN,
  usePrefetchSettings,
  writePrefetchSettings,
} from "@/lib/prefetchSettings";

export interface PrefetchSettingsDialogProps {
  open: boolean;
  onClose: () => void;
}

/**
 * Development-only. A separate component so production builds drop it together
 * with its subscription, and so counter updates do not re-render the form.
 */
function PrefetchTelemetrySection() {
  const telemetry = usePrefetchTelemetry(useQueryClient());

  return (
    <section aria-label="Prefetch telemetry" className="rounded border border-slate-800 bg-slate-950/60 p-3">
      <p className="font-mono text-[10px] uppercase tracking-label text-slate-500">Dev telemetry</p>
      <dl className="mt-2 grid grid-cols-3 gap-2 font-mono text-xs">
        <div>
          <dt className="text-slate-500">hits</dt>
          <dd className="text-slate-200">{formatNumber(telemetry.hits)}</dd>
        </div>
        <div>
          <dt className="text-slate-500">misses</dt>
          <dd className="text-slate-200">{formatNumber(telemetry.misses)}</dd>
        </div>
        <div>
          <dt className="text-slate-500">evictions</dt>
          <dd className="text-slate-200">{formatNumber(telemetry.evictions)}</dd>
        </div>
      </dl>
      <p className="mt-2 font-mono text-[10px] text-slate-500">
        active keys: {formatNumber(telemetry.activeKeys.length)}
      </p>
      <ul className="mt-1 max-h-24 space-y-0.5 overflow-y-auto font-mono text-[10px] text-slate-500">
        {telemetry.activeKeys.map((key) => (
          <li key={key} className="truncate" title={key}>
            {key}
          </li>
        ))}
      </ul>
    </section>
  );
}

/**
 * User-level prefetch preferences. Hovering a long list is speculative work,
 * so people can lower the cache budget or turn it off entirely. The telemetry
 * section is development-only.
 */
export function PrefetchSettingsDialog({ open, onClose }: PrefetchSettingsDialogProps) {
  const settings = usePrefetchSettings();
  const queryClient = useQueryClient();

  // Looking the budget up applies the current settings, so lowering the limit
  // here evicts right away instead of on the next prefetch.
  useEffect(() => {
    getPrefetchBudget(queryClient);
  }, [queryClient, settings]);

  return (
    <Dialog open={open} onClose={onClose} title="Prefetch settings">
      <div className="space-y-4 text-sm text-slate-300">
        <label className="flex items-start gap-2">
          <input
            type="checkbox"
            checked={settings.enabled}
            onChange={(event) => writePrefetchSettings({ enabled: event.target.checked })}
            className="mt-0.5 h-4 w-4 rounded border-slate-600 bg-slate-900 text-indigo-500 focus:ring-indigo-500"
          />
          <span>
            Prefetch on hover and focus
            <span className="mt-0.5 block text-xs text-slate-500">
              Warms boards, tasks, reviews and triage rows before you open them.
            </span>
          </span>
        </label>

        <label className="block space-y-1">
          <span className="block text-xs font-medium uppercase tracking-wide text-slate-400">Cache budget</span>
          <span className="flex items-center gap-2">
            <Input
              type="number"
              min={PREFETCH_BUDGET_MIN}
              max={PREFETCH_BUDGET_MAX}
              value={settings.budget}
              disabled={!settings.enabled}
              onChange={(event) => writePrefetchSettings({ budget: Number(event.target.value) })}
              aria-label="Prefetch cache budget"
              className="w-24"
            />
            <span className="text-xs text-slate-500">
              prefetched queries kept ({PREFETCH_BUDGET_MIN}-{PREFETCH_BUDGET_MAX})
            </span>
          </span>
        </label>

        <label className="flex items-start gap-2">
          <input
            type="checkbox"
            checked={settings.idleWarmup}
            disabled={!settings.enabled}
            onChange={(event) => writePrefetchSettings({ idleWarmup: event.target.checked })}
            className="mt-0.5 h-4 w-4 rounded border-slate-600 bg-slate-900 text-indigo-500 focus:ring-indigo-500"
          />
          <span>
            Warm likely next queries when idle
            <span className="mt-0.5 block text-xs text-slate-500">
              Opt-in. Uses spare browser time, respects data saver and offline mode, and stays inside the cache budget.
            </span>
          </span>
        </label>

        {import.meta.env.DEV ? <PrefetchTelemetrySection /> : null}

        <div className="flex justify-end">
          <Button onClick={onClose}>Done</Button>
        </div>
      </div>
    </Dialog>
  );
}
