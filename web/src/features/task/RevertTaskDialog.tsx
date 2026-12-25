import { useEffect, useState } from "react";
import { Button } from "@/components/ui/Button";
import { Dialog } from "@/components/ui/Dialog";
import { Textarea } from "@/components/ui/Textarea";
import { formatNumber } from "@/lib/format";

export const REVERT_REASON_MIN = 3;
export const REVERT_REASON_MAX = 2000;

export interface RevertTaskDialogProps {
  open: boolean;
  cardLabel?: string;
  fromState: string;
  toState: string;
  expectedVersion: number;
  pending?: boolean;
  error?: string | null;
  onClose: () => void;
  onConfirm: (reason: string) => void;
}

/**
 * Reason-required confirmation for returning a card to an earlier state.
 * The expected version is shown so a stale tab is obvious; the server still
 * performs the authoritative optimistic check.
 */
export function RevertTaskDialog({
  open,
  cardLabel,
  fromState,
  toState,
  expectedVersion,
  pending = false,
  error = null,
  onClose,
  onConfirm,
}: RevertTaskDialogProps) {
  const [reason, setReason] = useState("");

  useEffect(() => {
    if (open) setReason("");
  }, [open]);

  const trimmed = reason.trim();
  const valid = trimmed.length >= REVERT_REASON_MIN && trimmed.length <= REVERT_REASON_MAX;

  return (
    <Dialog open={open} onClose={onClose} title={`Revert ${cardLabel ?? "card"}`}>
      <div className="space-y-3">
        <p className="text-xs leading-relaxed text-slate-400">
          The card moves from <span className="font-mono text-slate-200">{fromState}</span> back to{" "}
          <span className="font-mono text-slate-200">{toState}</span>. The reason and both states are recorded
          in history and the audit log. If someone changed the card since it loaded, the server refuses the
          revert instead of overwriting their work.
        </p>
        <p className="text-[11px] text-slate-500">Expected card version: {expectedVersion}</p>
        <Textarea
          rows={3}
          value={reason}
          maxLength={REVERT_REASON_MAX}
          placeholder="Why is this card being reverted?"
          aria-label="Revert reason"
          aria-describedby="revert-reason-help"
          aria-invalid={trimmed.length > 0 && !valid ? true : undefined}
          data-autofocus
          onChange={(event) => setReason(event.target.value)}
        />
        <div className="flex items-center justify-between gap-3">
          <span
            id="revert-reason-help"
            className={trimmed.length > 0 && !valid ? "text-[11px] text-red-400" : "text-[11px] text-slate-500"}
          >
            {formatNumber(trimmed.length)}/{formatNumber(REVERT_REASON_MAX)} · at least {formatNumber(REVERT_REASON_MIN)} characters
          </span>
          <div className="flex gap-2">
            <Button size="sm" variant="ghost" disabled={pending} onClick={onClose}>
              Keep card
            </Button>
            <Button size="sm" variant="primary" disabled={!valid || pending} onClick={() => onConfirm(trimmed)}>
              {pending ? "Reverting..." : `Revert to ${toState}`}
            </Button>
          </div>
        </div>
        {error ? (
          <div className="rounded-md border border-red-900/60 bg-red-950/40 px-3 py-2 text-xs text-red-300">{error}</div>
        ) : null}
      </div>
    </Dialog>
  );
}
