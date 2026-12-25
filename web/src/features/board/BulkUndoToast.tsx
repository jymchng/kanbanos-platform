import { Button } from "@/components/ui/Button";
import { cn } from "@/components/ui/cn";
import { formatNumber } from "@/lib/format";
import type { BulkRedoOutcome, BulkUndoOutcome, BulkUndoStep } from "./bulkActions";
import type { BulkUndoOffer } from "./useBulkUndo";
import type { RedoOffer } from "./useRedoWindow";

export interface BulkUndoToastProps {
  offer: BulkUndoOffer | null;
  pending: boolean;
  outcomes: BulkUndoOutcome[];
  onUndo: () => void;
  onDismiss: () => void;
  redoOffer?: RedoOffer<BulkUndoStep[]> | null;
  redoPending?: boolean;
  redoOutcomes?: BulkRedoOutcome[];
  onRedo?: () => void;
}

/** Bottom-right undo window, then the per-card undo result. */
export function BulkUndoToast({
  offer,
  pending,
  outcomes,
  onUndo,
  onDismiss,
  redoOffer = null,
  redoPending = false,
  redoOutcomes = [],
  onRedo,
}: BulkUndoToastProps) {
  if (!offer && outcomes.length === 0 && !redoOffer && redoOutcomes.length === 0) return null;
  const succeeded = outcomes.filter((outcome) => outcome.ok).length;
  const failed = outcomes.length - succeeded;

  return (
    <div
      role="status"
      aria-live="polite"
      className="fixed bottom-4 right-4 z-50 w-80 rounded border border-slate-700 bg-slate-900 p-3 shadow-2xl"
    >
      {offer ? (
        <>
          <p className="text-xs text-slate-200">
            Bulk action applied to {formatNumber(offer.steps.length)} card{offer.steps.length === 1 ? "" : "s"}.
          </p>
          <p className="mt-0.5 font-mono text-[10px] uppercase tracking-wide text-slate-500">
            Undo is available briefly
          </p>
          <div className="mt-2 flex items-center gap-2">
            <Button size="sm" variant="primary" onClick={onUndo} disabled={pending}>
              {pending ? "Undoing…" : "Undo"}
            </Button>
            <Button size="sm" variant="ghost" onClick={onDismiss} disabled={pending}>
              Dismiss
            </Button>
          </div>
        </>
      ) : (
        <>
          <p className={cn("font-mono text-[10px] uppercase tracking-wide", failed > 0 ? "text-amber-300" : "text-emerald-300")}>
            {formatNumber(succeeded)} undone{failed > 0 ? ` · ${formatNumber(failed)} failed` : ""}
          </p>
          <ul aria-label="Undo results" className="mt-1 max-h-28 overflow-y-auto">
            {outcomes.map((outcome) => (
              <li
                key={outcome.cardId}
                className={cn("flex items-baseline gap-2 py-0.5 text-[11px]", outcome.ok ? "text-slate-400" : "text-red-300")}
              >
                <span aria-hidden="true">{outcome.ok ? "✓" : "✗"}</span>
                <span className="font-mono text-slate-500">#{outcome.number}</span>
                <span className="min-w-0 truncate">{outcome.ok ? "restored" : outcome.error}</span>
              </li>
            ))}
          </ul>
          {redoOffer ? (
            <div className="mt-2 flex items-center gap-2">
              <Button size="sm" variant="primary" onClick={onRedo} disabled={redoPending}>
                {redoPending ? "Redoing…" : "Redo"}
              </Button>
              <Button size="sm" variant="ghost" onClick={onDismiss} disabled={redoPending}>
                Dismiss
              </Button>
            </div>
          ) : (
            <Button size="sm" variant="ghost" className="mt-1" onClick={onDismiss}>
              Close
            </Button>
          )}
          {redoOutcomes.length > 0 ? (
            <ul aria-label="Redo results" className="mt-1 max-h-24 overflow-y-auto">
              {redoOutcomes.map((outcome) => (
                <li
                  key={outcome.cardId}
                  className={cn("flex items-baseline gap-2 py-0.5 text-[11px]", outcome.ok ? "text-slate-400" : "text-red-300")}
                >
                  <span aria-hidden="true">{outcome.ok ? "✓" : "✗"}</span>
                  <span className="font-mono text-slate-500">#{outcome.number}</span>
                  <span className="min-w-0 truncate">{outcome.ok ? "reapplied" : outcome.error}</span>
                </li>
              ))}
            </ul>
          ) : null}
        </>
      )}
    </div>
  );
}
