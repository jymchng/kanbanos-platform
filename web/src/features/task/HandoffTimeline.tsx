import { FormEvent, ReactNode, useState } from "react";
import { ApiError, TaskHandoff } from "@/lib/api";
import { Badge } from "@/components/ui/Badge";
import { Button } from "@/components/ui/Button";
import { EmptyState } from "@/components/ui/EmptyState";
import { ErrorState } from "@/components/ui/ErrorState";
import { Input } from "@/components/ui/Input";
import { SkeletonList } from "@/components/ui/Skeleton";
import { Textarea } from "@/components/ui/Textarea";
import { useToast } from "@/components/feedback/Toast";
import { formatDateTime, formatNumber, formatRelative } from "@/lib/format";
import {
  emptyHandoffDraft,
  HandoffDraft,
  handoffDraftToInput,
  handoffParty,
  handoffSourceLabel,
  isExternalLink,
  sortHandoffs,
  validateHandoffDraft,
} from "./handoffHelpers";
import { useCreateTaskHandoff } from "./useTaskCollaboration";

export interface HandoffTimelineProps {
  taskId: string;
  handoffs: TaskHandoff[];
  isLoading: boolean;
  error: unknown;
  onRetry: () => void;
  nameOf: (identityId: string) => string;
}

function errorText(error: unknown): string | undefined {
  if (error instanceof ApiError) return `${error.message} (${error.code})`;
  if (error instanceof Error) return error.message;
  return undefined;
}

/**
 * The handoff timeline in the task drawer: structured baton passes newest
 * first, with roles, decisions, artifact links and open questions, plus a form
 * to record a new one.
 */
export function HandoffTimeline({ taskId, handoffs, isLoading, error, onRetry, nameOf }: HandoffTimelineProps) {
  const [formOpen, setFormOpen] = useState(false);
  const ordered = sortHandoffs(handoffs);

  return (
    <section aria-labelledby="handoff-timeline-heading" className="space-y-3">
      <div className="flex flex-wrap items-center gap-2">
        <h3 id="handoff-timeline-heading" className="text-xs font-semibold uppercase tracking-wide text-slate-400">
          Handoffs
        </h3>
        {handoffs.length > 0 ? <Badge variant="slate">{formatNumber(handoffs.length)}</Badge> : null}
        <p className="text-[11px] text-slate-500">Structured baton passes, newest first.</p>
        {!formOpen ? (
          <Button size="sm" variant="outline" className="ml-auto" onClick={() => setFormOpen(true)}>
            Record handoff
          </Button>
        ) : null}
      </div>

      {formOpen ? (
        <RecordHandoffForm
          taskId={taskId}
          onCancel={() => setFormOpen(false)}
        />
      ) : null}

      {isLoading ? (
        <SkeletonList rows={3} />
      ) : error ? (
        <ErrorState
          title="Could not load handoffs"
          description={errorText(error) ?? "The handoff timeline is unavailable right now."}
          onRetry={onRetry}
        />
      ) : ordered.length === 0 ? (
        <EmptyState
          title="No handoffs yet"
          description="When work passes between roles or agents, the summary, decisions and open questions land here."
          action={
            <Button size="sm" variant="outline" onClick={() => setFormOpen(true)}>
              Record the first handoff
            </Button>
          }
        />
      ) : (
        <ol
          aria-labelledby="handoff-timeline-heading"
          className="relative ml-1.5 space-y-3 border-l border-slate-800 pl-4"
        >
          {ordered.map((handoff) => (
            <HandoffEntry key={handoff.id} handoff={handoff} nameOf={nameOf} />
          ))}
        </ol>
      )}
    </section>
  );
}

function HandoffEntry({ handoff, nameOf }: { handoff: TaskHandoff; nameOf: (id: string) => string }) {
  const decisions = handoff.decisions ?? [];
  const artifacts = handoff.artifact_links ?? [];
  const questions = handoff.open_questions ?? [];
  const from = handoffParty(handoff.from_role, handoff.from_identity_id, nameOf);
  const to = handoffParty(handoff.to_role, handoff.to_identity_id, nameOf);

  return (
    <li className="relative">
      <span
        aria-hidden="true"
        className="absolute -left-[21px] top-2 h-2.5 w-2.5 rounded-full border border-slate-600 bg-slate-950"
      />
      <article
        aria-label={`Handoff from ${from} to ${to}`}
        className="rounded-md border border-slate-800 bg-slate-900/70 p-3"
      >
        <div className="flex flex-wrap items-center gap-2 text-[11px] text-slate-500">
          <Badge variant={handoff.source === "delegation" ? "purple" : "slate"}>
            {handoffSourceLabel(handoff.source)}
          </Badge>
          {handoff.task_state ? <Badge variant="blue">{handoff.task_state}</Badge> : null}
          <time dateTime={handoff.created_at} title={formatDateTime(handoff.created_at)} className="ml-auto">
            {formatRelative(handoff.created_at)}
          </time>
        </div>

        <div className="mt-2 flex flex-wrap items-center gap-x-2 gap-y-1 text-xs">
          <span className="text-slate-500">From</span>
          <span className="font-medium text-slate-200">{from}</span>
          <span aria-hidden="true" className="text-slate-600">
            →
          </span>
          <span className="text-slate-500">To</span>
          <span className="font-medium text-slate-200">{to}</span>
        </div>

        <p className="mt-2 whitespace-pre-wrap break-words text-sm text-slate-300 [overflow-wrap:anywhere]">{handoff.summary}</p>

        {decisions.length > 0 ? (
          <div className="mt-2.5">
            <p className="text-[10px] font-semibold uppercase tracking-wide text-slate-500">Decisions</p>
            <ul className="mt-1 list-disc space-y-0.5 pl-4 text-xs text-slate-300">
              {decisions.map((decision, index) => (
                <li key={`${decision}-${index}`} className="break-words [overflow-wrap:anywhere]">{decision}</li>
              ))}
            </ul>
          </div>
        ) : null}

        {artifacts.length > 0 ? (
          <div className="mt-2.5">
            <p className="text-[10px] font-semibold uppercase tracking-wide text-slate-500">Artifacts</p>
            <ul className="mt-1 flex flex-wrap gap-x-3 gap-y-1 text-xs">
              {artifacts.map((artifact, index) => (
                <li key={`${artifact}-${index}`} className="min-w-0">
                  {isExternalLink(artifact) ? (
                    <a
                      href={artifact.trim()}
                      target="_blank"
                      rel="noopener noreferrer"
                      className="break-all text-indigo-300 underline decoration-indigo-700 underline-offset-2 hover:text-indigo-200"
                    >
                      {artifact}
                    </a>
                  ) : (
                    <code className="break-all rounded bg-slate-800 px-1 py-0.5 text-slate-300">{artifact}</code>
                  )}
                </li>
              ))}
            </ul>
          </div>
        ) : null}

        {questions.length > 0 ? (
          <div className="mt-2.5">
            <p className="text-[10px] font-semibold uppercase tracking-wide text-amber-400/80">Open questions</p>
            <ul className="mt-1 space-y-0.5 text-xs text-amber-200/90">
              {questions.map((question, index) => (
                <li key={`${question}-${index}`} className="flex gap-1.5">
                  <span aria-hidden="true" className="shrink-0">
                    ?
                  </span>
                  <span>{question}</span>
                </li>
              ))}
            </ul>
          </div>
        ) : null}
      </article>
    </li>
  );
}

function RecordHandoffForm({ taskId, onCancel }: { taskId: string; onCancel: () => void }) {
  const toast = useToast();
  const mutation = useCreateTaskHandoff(taskId);
  const [draft, setDraft] = useState<HandoffDraft>(emptyHandoffDraft);
  const validationError = validateHandoffDraft(draft);

  const setField = (field: keyof HandoffDraft) => (event: { target: { value: string } }) =>
    setDraft((current) => ({ ...current, [field]: event.target.value }));

  const submit = (event: FormEvent) => {
    event.preventDefault();
    if (validationError) return;
    mutation.mutate(handoffDraftToInput(draft), {
      onSuccess: () => {
        toast({ variant: "success", title: "Handoff recorded" });
        setDraft(emptyHandoffDraft());
        onCancel();
      },
      onError: (error: unknown) => {
        toast({
          variant: "error",
          title: "Could not record the handoff",
          description: errorText(error) ?? "Request failed",
        });
      },
    });
  };

  return (
    <form onSubmit={submit} className="space-y-3 rounded-md border border-slate-800 bg-slate-900/60 p-3">
      <div className="grid gap-3 sm:grid-cols-2">
        <Field label="From role">
          <Input value={draft.fromRole} onChange={setField("fromRole")} placeholder="implementation" maxLength={120} />
        </Field>
        <Field label="To role">
          <Input value={draft.toRole} onChange={setField("toRole")} placeholder="reviewer" maxLength={120} />
        </Field>
      </div>

      <Field label="Summary" required hint={`${formatNumber(draft.summary.length)}/${formatNumber(5000)}`}>
        <Textarea
          data-autofocus
          rows={3}
          maxLength={5000}
          value={draft.summary}
          onChange={setField("summary")}
          placeholder="What is being handed over, and what should the receiver know first?"
          aria-invalid={!!validationError}
          aria-describedby={validationError ? "handoff-summary-error" : undefined}
        />
      </Field>
      {validationError ? (
        <p id="handoff-summary-error" className="text-[11px] text-red-400">
          {validationError}
        </p>
      ) : null}

      <div className="grid gap-3 sm:grid-cols-3">
        <Field label="Decisions" hint="one per line">
          <Textarea rows={2} value={draft.decisions} onChange={setField("decisions")} placeholder="Chose X over Y" />
        </Field>
        <Field label="Artifact links" hint="one per line">
          <Textarea
            rows={2}
            value={draft.artifactLinks}
            onChange={setField("artifactLinks")}
            placeholder="https://github.com/…/pull/12"
          />
        </Field>
        <Field label="Open questions" hint="one per line">
          <Textarea
            rows={2}
            value={draft.openQuestions}
            onChange={setField("openQuestions")}
            placeholder="Do we need a migration?"
          />
        </Field>
      </div>

      <div className="flex flex-wrap items-center justify-end gap-2">
        <span className="mr-auto text-[11px] text-slate-500">
          {draft.summary.trim() ? `${formatNumber(draft.summary.trim().length)}/${formatNumber(5000)} characters` : "Summary is required."}
        </span>
        <Button type="button" size="sm" variant="ghost" onClick={onCancel} disabled={mutation.isPending}>
          Cancel
        </Button>
        <Button type="submit" size="sm" variant="primary" disabled={!!validationError || mutation.isPending}>
          {mutation.isPending ? "Recording…" : "Record handoff"}
        </Button>
      </div>
    </form>
  );
}

function Field({
  label,
  hint,
  required = false,
  children,
}: {
  label: string;
  hint?: string;
  required?: boolean;
  children: ReactNode;
}) {
  return (
    <label className="block text-sm">
      <span className="mb-1 flex items-center gap-1 text-[10px] font-semibold uppercase tracking-wide text-slate-400">
        {label}
        {required ? (
          <span className="text-red-400" aria-hidden="true">
            *
          </span>
        ) : null}
        {hint ? <span className="ml-auto font-normal normal-case tracking-normal text-slate-500">{hint}</span> : null}
      </span>
      {children}
    </label>
  );
}
