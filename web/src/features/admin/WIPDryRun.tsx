/** Previews which columns a WIP limit rule watches. No action is performed. */
import { useState } from "react";
import { Badge, Button, Card } from "@/components/ui";
import { dryRunWIPAutomation, type WIPPreview } from "@/lib/api";
import { formatNumber } from "@/lib/format";

export function WIPDryRun({ automationId }: { automationId: string }) {
  const [preview, setPreview] = useState<WIPPreview | null>(null);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");

  const run = async () => {
    setBusy(true);
    setError("");
    try {
      setPreview(await dryRunWIPAutomation(automationId));
    } catch (e) {
      setPreview(null);
      setError(e instanceof Error ? e.message : "Request failed");
    } finally {
      setBusy(false);
    }
  };

  return (
    <Card className="p-4">
      <div className="flex flex-wrap items-center gap-2">
        <h2 className="text-sm font-semibold text-slate-100">Dry run</h2>
        <p className="text-sm text-slate-400">See how full the watched columns are. No action is performed.</p>
        <Button size="sm" variant="secondary" className="ml-auto" disabled={busy} onClick={() => void run()}>
          {busy ? "Running..." : "Run dry run"}
        </Button>
      </div>
      {error ? <p role="alert" className="mt-2 text-sm text-red-300">{error}</p> : null}
      {preview ? (
        <>
          <p role="status" className="mt-3 text-sm text-slate-300">
            {preview.total === 0
              ? "No column has a WIP limit."
              : `Watched columns: ${formatNumber(preview.total)}. Over their limit now: ${formatNumber(preview.over)}.`}
            {preview.truncated ? ` The fullest ${formatNumber(preview.columns.length)} are listed.` : ""}
          </p>
          {preview.columns.length > 0 ? (
            <ul aria-label="Watched columns" className="mt-2 max-h-80 divide-y divide-slate-900 overflow-auto rounded border border-slate-800">
              {preview.columns.map((c) => (
                <li key={`${c.board_id}:${c.column_key}`} className="flex flex-wrap items-center gap-2 px-3 py-2 text-sm text-slate-300">
                  <span className="min-w-0 break-words">{c.board_name}: {c.column_label}</span>
                  <Badge>{formatNumber(c.count)} of {formatNumber(c.limit)}</Badge>
                  <span className="ml-auto text-xs text-slate-400">
                    {c.over
                      ? "Over the limit: runs again after it was back within it"
                      : `Runs when ${formatNumber(c.limit - c.count + 1)} more arrive`}
                  </span>
                </li>
              ))}
            </ul>
          ) : null}
        </>
      ) : null}
    </Card>
  );
}
