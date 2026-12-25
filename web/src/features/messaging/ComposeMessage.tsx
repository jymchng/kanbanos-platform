import { FormEvent, useEffect, useId, useState } from "react";
import type { AgentMessageKind } from "@/lib/api";
import { Badge, Button, Input, Select, Textarea } from "@/components/ui";
import { cn } from "@/components/ui/cn";
import { formatNumber } from "@/lib/format";
import {
  bodyByteLength,
  isUuid,
  newIdempotencyKey,
  parseComposeBody,
  previewOf,
  shortLabel,
  type BodyMode,
  type ComposeTarget,
  type ComposeValue,
  type ThreadItem,
} from "./messagingHelpers";

const MAX_BODY_BYTES = 64 * 1024;

function errorText(error: unknown): string {
  if (error instanceof Error) return error.message;
  if (error && typeof error === "object" && "message" in error) return String((error as { message: unknown }).message);
  return String(error);
}

export interface ComposeMessageProps {
  targets: ComposeTarget[];
  initialTargetKey?: string;
  defaultKind?: AgentMessageKind;
  /** The message a reply answers; enables the reply kind and fills routing fields. */
  replyTo?: ThreadItem | null;
  defaultTaskId?: string;
  defaultCorrelationId?: string;
  compact?: boolean;
  submitLabel?: string;
  /**
   * Sends the message. Resolve `true` to clear the editor (a new idempotency
   * key is generated); throw to show the error and keep the draft, including
   * its key, so a retry cannot duplicate the message.
   */
  onSend: (value: ComposeValue) => Promise<boolean>;
}

export function ComposeMessage({
  targets,
  initialTargetKey,
  defaultKind = "request",
  replyTo,
  defaultTaskId,
  defaultCorrelationId,
  compact = false,
  submitLabel = "Send message",
  onSend,
}: ComposeMessageProps) {
  const fieldId = useId();
  const [targetKey, setTargetKey] = useState(initialTargetKey ?? targets[0]?.key ?? "");
  const [kind, setKind] = useState<AgentMessageKind>(replyTo ? "reply" : defaultKind);
  const [mode, setMode] = useState<BodyMode>("text");
  const [raw, setRaw] = useState("");
  const [taskId, setTaskId] = useState(defaultTaskId ?? "");
  const [correlationId, setCorrelationId] = useState(defaultCorrelationId ?? "");
  const [idempotencyKey, setIdempotencyKey] = useState(newIdempotencyKey);
  const [localError, setLocalError] = useState<string | null>(null);
  const [sending, setSending] = useState(false);

  // The endpoint list can arrive after the first render.
  useEffect(() => {
    if (targets.length > 0 && !targets.some((target) => target.key === targetKey)) {
      setTargetKey(targets[0].key);
    }
  }, [targets, targetKey]);

  const target = targets.find((entry) => entry.key === targetKey) ?? null;
  const parsed = parseComposeBody(mode, raw);
  const bytes = parsed.ok ? bodyByteLength(parsed.value) : raw.length;
  const tooLarge = bytes > MAX_BODY_BYTES;
  const hintId = `${fieldId}-hint`;
  const errorId = `${fieldId}-error`;

  async function handleSubmit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    setLocalError(null);
    if (!target) {
      setLocalError("Choose who the message is for.");
      document.getElementById(`${fieldId}-to`)?.focus();
      return;
    }
    if (kind === "reply" && !replyTo) {
      setLocalError("A reply needs the message it answers; use Reply on a message.");
      return;
    }
    if (taskId.trim() && !isUuid(taskId)) {
      setLocalError("Related task must be a UUID.");
      return;
    }
    const body = parseComposeBody(mode, raw);
    if (!body.ok) {
      setLocalError(body.error);
      return;
    }
    if (bodyByteLength(body.value) > MAX_BODY_BYTES) {
      setLocalError("Body is larger than 64 KiB.");
      return;
    }
    setSending(true);
    try {
      const reset = await onSend({
        target,
        kind,
        body: body.value,
        replyTo: kind === "reply" ? replyTo?.messageId : undefined,
        taskId: taskId.trim() || undefined,
        correlationId: correlationId.trim() || undefined,
        idempotencyKey,
      });
      if (reset) {
        setRaw("");
        setIdempotencyKey(newIdempotencyKey());
      }
    } catch (error) {
      setLocalError(errorText(error));
    } finally {
      setSending(false);
    }
  }

  return (
    <form onSubmit={handleSubmit} className={cn("space-y-3", compact && "space-y-2")} aria-label="Compose a message">
      {targets.length > 1 ? (
        <div>
          <label htmlFor={`${fieldId}-to`} className="mb-1 block font-mono text-[10px] uppercase tracking-label text-slate-500">
            To
          </label>
          <Select
            id={`${fieldId}-to`}
            value={targetKey}
            onChange={(event) => setTargetKey(event.target.value)}
            aria-invalid={localError === "Choose who the message is for." ? true : undefined}
            aria-describedby={localError === "Choose who the message is for." ? errorId : undefined}
          >
            <optgroup label="Agents">
              {targets
                .filter((entry) => entry.group === "Agents")
                .map((entry) => (
                  <option key={entry.key} value={entry.key}>
                    {entry.title}
                    {entry.username ? ` (@${entry.username})` : ""}
                  </option>
                ))}
            </optgroup>
            <optgroup label="Topics">
              {targets
                .filter((entry) => entry.group === "Topics")
                .map((entry) => (
                  <option key={entry.key} value={entry.key}>
                    {entry.title}
                  </option>
                ))}
            </optgroup>
          </Select>
        </div>
      ) : target ? (
        <p className="flex flex-wrap items-center gap-2 text-xs text-slate-400">
          <span className="font-mono text-[10px] uppercase tracking-label text-slate-500">To</span>
          <span className="font-medium text-slate-200">{target.title}</span>
          {target.username ? <span className="font-mono text-[10px] text-slate-500">@{target.username}</span> : null}
          <Badge variant={target.group === "Topics" ? "purple" : "blue"}>
            {target.group === "Topics" ? "topic" : "agent"}
          </Badge>
        </p>
      ) : null}

      <div className="flex flex-wrap items-end gap-2">
        <div className="min-w-32">
          <label htmlFor={`${fieldId}-kind`} className="mb-1 block font-mono text-[10px] uppercase tracking-label text-slate-500">
            Kind
          </label>
          <Select id={`${fieldId}-kind`} value={kind} onChange={(event) => setKind(event.target.value as AgentMessageKind)}>
            <option value="request">Request</option>
            {replyTo ? <option value="reply">Reply</option> : null}
            <option value="event">Event</option>
          </Select>
        </div>
        <div className="ml-auto">
          <span className="mb-1 block font-mono text-[10px] uppercase tracking-label text-slate-500">Body format</span>
          <div role="group" aria-label="Body format" className="inline-flex rounded border border-slate-700">
            {(["text", "json"] as BodyMode[]).map((option) => (
              <button
                key={option}
                type="button"
                aria-pressed={mode === option}
                onClick={() => setMode(option)}
                className={cn(
                  "px-2.5 py-1 font-mono text-[10px] font-bold uppercase tracking-label transition-colors",
                  mode === option ? "bg-indigo-600 text-white" : "text-slate-400 hover:bg-slate-950 hover:text-slate-200",
                )}
              >
                {option}
              </button>
            ))}
          </div>
        </div>
      </div>

      {replyTo ? (
        <p className="rounded border border-slate-800 bg-slate-950/60 px-2.5 py-1.5 text-[11px] text-slate-400">
          Replying to <span className="font-medium text-slate-300">{replyTo.senderLabel}</span>
          {replyTo.seq !== undefined ? <span className="font-mono"> · #{replyTo.seq}</span> : null}
          <span className="ml-1 text-slate-500">“{previewOf(replyTo.body, 70)}”</span>
        </p>
      ) : null}

      <div>
        <div className="mb-1 flex items-baseline justify-between gap-2">
          <label htmlFor={`${fieldId}-body`} className="font-mono text-[10px] uppercase tracking-label text-slate-500">
            Message
          </label>
          <span
            className={cn(
              "font-mono text-[10px] tabular-nums",
              tooLarge ? "font-bold text-red-600" : "text-slate-500",
            )}
            aria-live="polite"
          >
            {formatNumber(bytes)} / {formatNumber(65_536)} bytes
          </span>
        </div>
        <Textarea
          id={`${fieldId}-body`}
          value={raw}
          onChange={(event) => setRaw(event.target.value)}
          rows={compact ? 3 : 5}
          placeholder={mode === "text" ? "Message text…" : '{"question": "…"}'}
          aria-describedby={`${hintId}${localError ? ` ${errorId}` : ""}`}
          aria-invalid={localError ? true : undefined}
          onKeyDown={(event) => {
            if ((event.metaKey || event.ctrlKey) && event.key === "Enter") {
              event.currentTarget.form?.requestSubmit();
            }
          }}
        />
        <p id={hintId} className="mt-1 text-[11px] text-slate-500">
          {mode === "text"
            ? "Text is sent as a JSON string. Switch to JSON to send a structured body."
            : "The body is sent as the JSON value you write."}{" "}
          <span className="font-mono">⌘/Ctrl + Enter</span> sends.
        </p>
      </div>

      <details className="rounded border border-slate-800 bg-slate-950/40 px-2.5 py-1.5">
        <summary className="cursor-pointer font-mono text-[10px] uppercase tracking-label text-slate-500 hover:text-slate-300">
          Routing details
        </summary>
        <div className="mt-2 grid gap-2 sm:grid-cols-2">
          <div>
            <label htmlFor={`${fieldId}-task`} className="mb-1 block font-mono text-[10px] uppercase tracking-label text-slate-500">
              Related task
            </label>
            <Input
              id={`${fieldId}-task`}
              value={taskId}
              onChange={(event) => setTaskId(event.target.value)}
              placeholder="optional task UUID"
              spellCheck={false}
            />
          </div>
          <div>
            <label
              htmlFor={`${fieldId}-correlation`}
              className="mb-1 block font-mono text-[10px] uppercase tracking-label text-slate-500"
            >
              Correlation id
            </label>
            <Input
              id={`${fieldId}-correlation`}
              value={correlationId}
              onChange={(event) => setCorrelationId(event.target.value)}
              maxLength={128}
              placeholder="optional thread key"
              spellCheck={false}
            />
          </div>
        </div>
        <p className="mt-2 text-[11px] text-slate-500">
          You need view access to the related task. Idempotency key{" "}
          <code className="font-mono text-slate-400">{shortLabel(idempotencyKey)}</code> is reused if you retry this draft.
        </p>
      </details>

      {localError ? (
        <p id={errorId} role="alert" className="rounded border border-red-800 bg-red-950/60 px-2.5 py-1.5 text-xs text-red-200">
          {localError}
        </p>
      ) : null}

      <div className="flex flex-wrap items-center justify-between gap-2">
        <span className="font-mono text-[10px] uppercase tracking-label text-slate-500">
          {kind} · {mode}
        </span>
        <Button type="submit" variant="primary" size={compact ? "sm" : "md"} disabled={sending || tooLarge}>
          {sending ? "Sending…" : submitLabel}
        </Button>
      </div>
    </form>
  );
}
