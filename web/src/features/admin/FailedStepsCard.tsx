import { useEffect, useRef, useState } from "react";
import { useMutation } from "@tanstack/react-query";
import { Button, Card, Dialog } from "@/components/ui";
import { changeFailedSteps, type StepFailures } from "@/lib/api";
import { formatDateTime, formatNumber } from "@/lib/format";
import { useFailedSteps } from "@/features/shell/FailedStepsNotice";

const STEPS: Record<string, string> = {
  automation: "Rules",
  notification: "Notifications",
  webhook: "Webhooks",
  agent_events: "Agent subscriptions",
};

/** What the worker could not do, with a way to try it again. Absent when all is well. */
export function FailedStepsCard() {
  const failed = useFailedSteps();
  const [message, setMessage] = useState<{ error?: boolean; text: string } | null>(null);
  const [removing, setRemoving] = useState<StepFailures | null>(null);
  const card = useRef<HTMLHeadingElement>(null);
  const messageBox = useRef<HTMLParagraphElement>(null);
  // The button that was pressed goes away with its row.
  useEffect(() => {
    if (message) messageBox.current?.focus();
  }, [message]);
  const change = useMutation({
    mutationFn: ({ action, row }: { action: "retry" | "dismiss"; row: StepFailures }) => changeFailedSteps(action, row),
    onSuccess: async ({ count }, { action }) => {
      setRemoving(null);
      await failed.refetch();
      setMessage({ text: action === "retry" ? `${formatNumber(count)} will be tried again within a minute.` : `${formatNumber(count)} removed.` });
    },
    onError: (e) => {
      setRemoving(null);
      setMessage({ error: true, text: `Nothing was changed. ${e instanceof Error ? e.message : String(e)}` });
    },
  });

  const failures = failed.data?.failures ?? [];
  const missing = failed.data?.missing_schema ?? [];
  const shown = failures.length > 0 || missing.length > 0 || message !== null;
  // The link in the notice leads here, and this is loaded after the page.
  useEffect(() => {
    if (shown && window.location.hash === "#failed-steps") card.current?.focus();
  }, [shown]);
  if (!shown) return null;

  return (
    <Card className="min-w-0 p-4">
      <h2 ref={card} id="failed-steps" tabIndex={-1} className="scroll-mt-4 text-sm font-semibold text-slate-100 outline-none">
        What did not run
      </h2>
      {message ? (
        <p
          ref={messageBox}
          tabIndex={-1}
          role={message.error ? "alert" : "status"}
          className={"mt-2 break-words text-sm outline-none " + (message.error ? "text-red-300" : "text-emerald-300")}
        >
          {message.text}
        </p>
      ) : null}
      {missing.length > 0 ? (
        <div className="mt-2 rounded border border-red-800 bg-red-950/60 px-3 py-2 text-sm text-red-200">
          <p>The database lacks something that this version needs. Whoever runs this server has to run the migrations.</p>
          <ul className="mt-1 list-disc break-words pl-5 font-mono text-xs">
            {missing.map((name) => <li key={name}>{name}</li>)}
          </ul>
        </div>
      ) : null}
      {failures.length > 0 ? (
        <>
          <p className="mt-2 text-sm text-slate-400">
            Each is tried 8 times within about 18 hours. Then fix the cause and try it again here. The full error is in the log of the worker.
          </p>
          <ul className="mt-3 divide-y divide-slate-800 border-y border-slate-800">
            {failures.map((row) => {
              const name = `${STEPS[row.step] ?? row.step} for ${row.event_type}`;
              return (
                <li key={name} className="flex flex-wrap items-center gap-x-4 gap-y-2 py-3 text-sm">
                  <div className="min-w-0 flex-1 basis-64">
                    <p className="text-slate-200">
                      <strong>{STEPS[row.step] ?? row.step}</strong> for <span className="font-mono text-xs">{row.event_type}</span>
                    </p>
                    <p className="mt-0.5 text-slate-300">
                      {[
                        row.given_up > 0 ? `${formatNumber(row.given_up)} given up` : "",
                        row.retrying > 0 ? `${formatNumber(row.retrying)} still being tried` : "",
                      ].filter(Boolean).join(", ")}
                      {`, last on ${formatDateTime(row.last_at)}`}
                    </p>
                    <p className="mt-0.5 break-words text-xs text-slate-400">{row.last_error}</p>
                  </div>
                  {row.given_up > 0 ? (
                    <div className="flex gap-2">
                      <Button size="sm" aria-label={`Try again: ${name}`} disabled={change.isPending} onClick={() => change.mutate({ action: "retry", row })}>
                        Try again
                      </Button>
                      <Button size="sm" variant="ghost" aria-label={`Remove: ${name}`} disabled={change.isPending} onClick={() => setRemoving(row)}>
                        Remove
                      </Button>
                    </div>
                  ) : null}
                </li>
              );
            })}
          </ul>
        </>
      ) : null}
      {removing ? (
        <Dialog open onClose={() => setRemoving(null)} title="Remove without running">
          <p className="text-sm text-slate-300">
            {STEPS[removing.step] ?? removing.step} for <span className="font-mono text-xs">{removing.event_type}</span>:{" "}
            {formatNumber(removing.given_up)} will never run. This cannot be undone.
          </p>
          <div className="mt-4 flex justify-end gap-2">
            <Button variant="secondary" onClick={() => setRemoving(null)}>Cancel</Button>
            <Button variant="destructive" disabled={change.isPending} onClick={() => change.mutate({ action: "dismiss", row: removing })}>Remove</Button>
          </div>
        </Dialog>
      ) : null}
    </Card>
  );
}
