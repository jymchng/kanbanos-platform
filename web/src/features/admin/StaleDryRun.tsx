/** Previews which cards a stale-card rule acts on. No action is performed. */
import { useState } from "react";
import { Link, useParams } from "react-router-dom";
import { Badge, Button, Card } from "@/components/ui";
import { dryRunStaleAutomation, type StalePreview } from "@/lib/api";
import { formatDateTime, formatNumber } from "@/lib/format";

export function StaleDryRun({ automationId }: { automationId: string }) {
  const { workspaceId = "" } = useParams();
  const [preview, setPreview] = useState<StalePreview | null>(null);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");

  const run = async () => {
    setBusy(true);
    setError("");
    try {
      setPreview(await dryRunStaleAutomation(automationId));
    } catch (e) {
      setError(e instanceof Error ? e.message : "Request failed");
    } finally {
      setBusy(false);
    }
  };

  return (
    <Card className="p-4">
      <div className="flex flex-wrap items-center gap-2">
        <h2 className="text-sm font-semibold text-slate-100">Dry run</h2>
        <p className="text-sm text-slate-400">See which cards match now. No action is performed.</p>
        <Button size="sm" variant="secondary" className="ml-auto" disabled={busy} onClick={() => void run()}>
          {busy ? "Running..." : "Run dry run"}
        </Button>
      </div>
      {error ? <p role="alert" className="mt-2 text-sm text-red-300">{error}</p> : null}
      {preview ? (
        <>
          <p role="status" className="mt-3 text-sm text-slate-300">
            {preview.total === 0
              ? "No card matches."
              : `Matching cards: ${formatNumber(preview.total)}. Not handled yet: ${formatNumber(preview.pending)}.`}
            {preview.truncated ? ` The first ${formatNumber(preview.matches.length)} are listed.` : ""}
          </p>
          {preview.matches.length > 0 ? (
            <ul aria-label="Matching cards" className="mt-2 max-h-80 divide-y divide-slate-900 overflow-auto rounded border border-slate-800">
              {preview.matches.map((match) => (
                <li key={match.task_id} className="flex flex-wrap items-center gap-2 px-3 py-2 text-sm">
                  <Link
                    className="min-w-0 break-words text-indigo-300 underline decoration-indigo-800 hover:text-indigo-200"
                    to={`/workspaces/${workspaceId}/tasks?task=${match.task_id}`}
                  >
                    {match.title}
                  </Link>
                  <Badge>{match.state_key}</Badge>
                  <span className="ml-auto text-xs text-slate-400">
                    {match.already_fired ? "Already handled" : `In this state since ${formatDateTime(match.entered_at)}`}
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
