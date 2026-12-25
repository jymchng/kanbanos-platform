import { useEffect, useState } from "react";
import { Button } from "@/components/ui/Button";
import { Dialog } from "@/components/ui/Dialog";
import { Textarea } from "@/components/ui/Textarea";
import { formatNumber } from "@/lib/format";

export const CANCEL_REASON_MIN = 3;
export const CANCEL_REASON_MAX = 2000;

export interface CancelTaskDialogProps {
  open: boolean;
  /** Human-readable card reference, e.g. "#42 Fix login". */
  cardLabel?: string;
  pending?: boolean;
  error?: string | null;
  onClose: () => void;
  onConfirm: (reason: string) => void;
}

/**
 * Reason-required confirmation dialog for cancelling a card. The server is
 * the authority on validation; the local check only disables submission
 * early and mirrors the same 3-2000 character bounds.
 */
export function CancelTaskDialog({
  open,
  cardLabel,
  pending = false,
  error = null,
  onClose,
  onConfirm,
}: CancelTaskDialogProps) {
  const [reason, setReason] = useState("");

  useEffect(() => {
    if (open) setReason("");
  }, [open]);

  const trimmed = reason.trim();
  const valid = trimmed.length >= CANCEL_REASON_MIN && trimmed.length <= CANCEL_REASON_MAX;

  return (
    <Dialog open={open} onClose={onClose} title={`Cancel ${cardLabel ?? "card"}`}>
      <div className="space-y-3">
        <p className="text-xs leading-relaxed text-slate-400">
          The card keeps its history but leaves active work. The reason is stored on the card, added as a
          system comment and recorded in the audit log.
        </p>
        <Textarea
          rows={3}
          value={reason}
          maxLength={CANCEL_REASON_MAX}
          placeholder="Why is this card being cancelled?"
          aria-label="Cancellation reason"
          aria-describedby="cancellation-reason-help"
          aria-invalid={trimmed.length > 0 && !valid ? true : undefined}
          data-autofocus
          onChange={(event) => setReason(event.target.value)}
        />
        <div className="flex items-center justify-between gap-3">
          <span id="cancellation-reason-help" className={trimmed.length > 0 && !valid ? "text-[11px] text-red-400" : "text-[11px] text-slate-500"}>
            {formatNumber(trimmed.length)}/{formatNumber(CANCEL_REASON_MAX)} · at least {formatNumber(CANCEL_REASON_MIN)} characters
          </span>
          <div className="flex gap-2">
            <Button size="sm" variant="ghost" disabled={pending} onClick={onClose}>
              Keep card
            </Button>
            <Button size="sm" variant="destructive" disabled={!valid || pending} onClick={() => onConfirm(trimmed)}>
              {pending ? "Cancelling..." : "Cancel card"}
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
