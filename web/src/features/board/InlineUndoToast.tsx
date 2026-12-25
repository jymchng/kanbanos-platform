import { Button } from "@/components/ui/Button";
import { cn } from "@/components/ui/cn";
import { formatNumber } from "@/lib/format";
import type { QuickEditRedoOutcome, QuickEditUndo, QuickEditUndoOutcome } from "./useQuickEditCard";
import type { RedoOffer } from "./useRedoWindow";

export interface InlineUndoToastProps {
  offer: QuickEditUndo | null;
  pending: boolean;
  outcome: QuickEditUndoOutcome | null;
  onUndo: () => void;
  onDismiss: () => void;
  redoOffer?: RedoOffer<QuickEditUndo> | null;
  redoPending?: boolean;
  redoOutcome?: QuickEditRedoOutcome | null;
  onRedo?: () => void;
}

/** Bottom-right undo window for inline title/priority/due-date edits. */
export function InlineUndoToast({
  offer,
  pending,
  outcome,
  onUndo,
  onDismiss,
  redoOffer = null,
  redoPending = false,
  redoOutcome = null,
  onRedo,
}: InlineUndoToastProps) {
  if (!offer && !outcome && !redoOffer && !redoOutcome) return null;
  return (
    <div
      role="status"
      aria-live="polite"
      className="fixed bottom-4 left-4 z-50 w-80 rounded border border-slate-700 bg-slate-900 p-3 shadow-2xl"
    >
      {offer ? (
        <>
          <p className="text-xs text-slate-200">
            Edited #{offer.number}: {offer.fields.join(", ")}.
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
      ) : outcome ? (
        <>
          <p
            className={cn(
              "font-mono text-[10px] uppercase tracking-wide",
              outcome.conflicts.length > 0 ? "text-amber-300" : "text-emerald-300",
            )}
          >
            {formatNumber(outcome.reversed.length)} field{outcome.reversed.length === 1 ? "" : "s"} restored
            {outcome.conflicts.length > 0 ? ` · ${formatNumber(outcome.conflicts.length)} conflict${outcome.conflicts.length === 1 ? "" : "s"}` : ""}
          </p>
          <ul aria-label="Undo results" className="mt-1 max-h-28 overflow-y-auto">
            {outcome.reversed.map((field) => (
              <li key={field} className="py-0.5 text-[11px] text-slate-400">
                <span aria-hidden="true">✓</span> <span className="font-mono">{field}</span> restored
              </li>
            ))}
            {outcome.conflicts.map((conflict) => (
              <li key={conflict.field} className="py-0.5 text-[11px] text-red-300">
                <span aria-hidden="true">✗</span> <span className="font-mono">{conflict.field}</span>{" "}
                {conflict.reason}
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
          {redoOutcome ? (
            <ul aria-label="Redo results" className="mt-1 max-h-24 overflow-y-auto">
              {redoOutcome.reversed.map((field) => (
                <li key={field} className="py-0.5 text-[11px] text-slate-400">
                  <span aria-hidden="true">✓</span> <span className="font-mono">{field}</span> reapplied
                </li>
              ))}
              {redoOutcome.conflicts.map((conflict) => (
                <li key={conflict.field} className="py-0.5 text-[11px] text-red-300">
                  <span aria-hidden="true">✗</span> <span className="font-mono">{conflict.field}</span>{" "}
                  {conflict.reason}
                </li>
              ))}
            </ul>
          ) : null}
        </>
      ) : null}
    </div>
  );
}
