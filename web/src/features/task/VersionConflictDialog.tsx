import { Button } from "@/components/ui/Button";
import { Dialog } from "@/components/ui/Dialog";
import type { VersionConflictDetails } from "@/lib/api";
import { formatDateTime } from "@/lib/format";

export interface VersionConflictDialogProps {
  open: boolean;
  /** Structured 409 details; null when the server sent none. */
  details: VersionConflictDetails | null;
  nameOf: (identityId: string) => string;
  /** Human-readable card reference, e.g. "#42 Fix login". */
  cardLabel?: string;
  pending?: boolean;
  error?: string | null;
  /** Load the current version and keep the draft for the user to review. */
  onReload: () => void;
  /** Re-apply the draft on top of the latest version and save it. */
  onReapply: () => void;
  /** Keep editing against the stale version (nothing is overwritten). */
  onClose: () => void;
}

/** Render a diff value without dumping [object Object] on the user. */
function formatValue(value: unknown): string {
  if (value === null || value === undefined) return "(empty)";
  if (typeof value === "string") return value === "" ? "(empty)" : value;
  if (typeof value === "number" || typeof value === "boolean") return String(value);
  try {
    return JSON.stringify(value);
  } catch {
    return String(value);
  }
}

/**
 * Shown when an optimistic-concurrency update loses a race. It explains who
 * changed the card, shows the per-field diff of the user's edit against the
 * stored row, and lets them reload or re-apply. It never overwrites silently.
 */
export function VersionConflictDialog({
  open,
  details,
  nameOf,
  cardLabel,
  pending = false,
  error = null,
  onReload,
  onReapply,
  onClose,
}: VersionConflictDialogProps) {
  const diff = Object.entries(details?.field_diff ?? {});
  const actor = details?.actor?.id ? nameOf(details.actor.id) : details?.actor?.type;
  const when = details?.timestamp ? formatDateTime(details.timestamp) : null;

  return (
    <Dialog open={open} onClose={onClose} title={`This card changed while you were editing${cardLabel ? ` ${cardLabel}` : ""}`} widthClassName="max-w-lg">
      <div className="space-y-4">
        <p className="text-xs leading-relaxed text-slate-400">
          Someone else saved a newer version of this card. Your edit was not applied and nothing was
          overwritten. Reload the latest version, or re-apply your edit on top of it.
        </p>

        <dl className="grid grid-cols-1 gap-x-4 gap-y-2 text-xs sm:grid-cols-2">
          <div>
            <dt className="text-[10px] uppercase tracking-wide text-slate-500">Your version</dt>
            <dd className="text-slate-200">{details?.expected_version ?? "unknown"}</dd>
          </div>
          <div>
            <dt className="text-[10px] uppercase tracking-wide text-slate-500">Current version</dt>
            <dd className="text-slate-200">{details?.current_version ?? "unknown"}</dd>
          </div>
          <div>
            <dt className="text-[10px] uppercase tracking-wide text-slate-500">Changed by</dt>
            <dd className="break-all text-slate-200">{actor ?? "unknown"}</dd>
          </div>
          <div>
            <dt className="text-[10px] uppercase tracking-wide text-slate-500">Changed at</dt>
            <dd className="text-slate-200">{when ?? "unknown"}</dd>
          </div>
        </dl>

        {diff.length > 0 ? (
          <div className="overflow-hidden rounded-md border border-slate-800">
            <table className="w-full table-fixed text-left text-xs">
              <caption className="sr-only">Fields that differ between your edit and the current card</caption>
              <thead className="bg-slate-900/80 text-[10px] uppercase tracking-wide text-slate-500">
                <tr>
                  <th scope="col" className="w-1/3 px-3 py-1.5 font-medium">Field</th>
                  <th scope="col" className="w-1/3 px-3 py-1.5 font-medium">Your edit</th>
                  <th scope="col" className="w-1/3 px-3 py-1.5 font-medium">Current</th>
                </tr>
              </thead>
              <tbody className="divide-y divide-slate-800">
                {diff.map(([field, change]) => (
                  <tr key={field} className="align-top">
                    <th scope="row" className="break-all px-3 py-1.5 text-left font-mono text-[11px] font-normal text-slate-400">
                      {field}
                    </th>
                    <td className="break-all px-3 py-1.5 text-indigo-200">{formatValue(change.submitted)}</td>
                    <td className="break-all px-3 py-1.5 text-slate-200">{formatValue(change.current)}</td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        ) : (
          <p className="rounded-md border border-slate-800 bg-slate-900/70 px-3 py-2 text-xs text-slate-400">
            The server did not return a field diff for this conflict. Reload to see the latest card before
            editing again.
          </p>
        )}

        {details?.winning_fields && details.winning_fields.length > 0 ? (
          <p className="text-[11px] text-slate-500">
            Last change touched: <span className="text-slate-300">{details.winning_fields.join(", ")}</span>
          </p>
        ) : null}

        {error ? (
          <div className="rounded-md border border-red-900/60 bg-red-950/40 px-3 py-2 text-xs text-red-300">{error}</div>
        ) : null}

        <div className="flex flex-wrap items-center justify-end gap-2">
          <Button size="sm" variant="ghost" disabled={pending} onClick={onClose}>
            Keep editing
          </Button>
          <Button size="sm" variant="outline" disabled={pending} onClick={onReload}>
            Reload latest
          </Button>
          <Button size="sm" variant="primary" disabled={pending} onClick={onReapply}>
            {pending ? "Re-applying..." : "Re-apply my edit"}
          </Button>
        </div>
      </div>
    </Dialog>
  );
}
