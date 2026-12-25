import { Button } from "@/components/ui/Button";
import { Dialog } from "@/components/ui/Dialog";
import type { ConflictRow } from "./saveConflict";

/**
 * Shown when settings were saved by someone else after this form was opened.
 * Nothing was saved and the form keeps its input until the person chooses.
 */
export function SaveConflictDialog({
  what,
  rows,
  pending,
  onReload,
  onSaveAgain,
  onClose,
}: {
  /** What was being saved, e.g. "board". */
  what: string;
  rows: ConflictRow[];
  pending: boolean;
  onReload: () => void;
  onSaveAgain: () => void;
  onClose: () => void;
}) {
  return (
    <Dialog open onClose={onClose} title={`Someone else changed this ${what}`} widthClassName="max-w-2xl">
      <div className="space-y-4">
        <p className="text-sm text-slate-300">
          It was saved after you opened it, so your changes are not saved yet. They are still in the form.
        </p>
        {rows.length > 0 ? (
          <div className="overflow-x-auto rounded-md border border-slate-800">
            <table className="w-full text-left text-xs">
              <caption className="sr-only">What changed since you opened this {what}</caption>
              <thead className="bg-slate-900/80 text-slate-400">
                <tr>
                  <th scope="col" className="px-3 py-1.5 font-medium">Changed</th>
                  <th scope="col" className="px-3 py-1.5 font-medium">When you opened it</th>
                  <th scope="col" className="px-3 py-1.5 font-medium">Now</th>
                  <th scope="col" className="px-3 py-1.5 font-medium">If you save again</th>
                </tr>
              </thead>
              <tbody className="divide-y divide-slate-800 text-slate-300">
                {rows.map((row) => (
                  <tr key={row.field} className="align-top">
                    <th scope="row" className="break-words px-3 py-1.5 font-normal text-slate-400">{row.field}</th>
                    <td className="break-words px-3 py-1.5">{row.before || "(empty)"}</td>
                    <td className="break-words px-3 py-1.5">{row.now || "(empty)"}</td>
                    <td className="break-words px-3 py-1.5">
                      {row.after === row.now ? (
                        "Stays as it is now"
                      ) : (
                        <strong className="font-semibold text-amber-200">{row.after || "(empty)"}</strong>
                      )}
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        ) : (
          <p className="text-sm text-slate-400">The settings shown on this page are the same as before.</p>
        )}
        <div className="flex flex-wrap items-center justify-end gap-2">
          <Button size="sm" variant="ghost" disabled={pending} onClick={onClose}>Keep editing</Button>
          <Button size="sm" variant="outline" disabled={pending} onClick={onReload}>
            Discard my changes and load theirs
          </Button>
          <Button size="sm" variant="primary" disabled={pending} onClick={onSaveAgain}>
            Save again with my changes
          </Button>
        </div>
      </div>
    </Dialog>
  );
}
