import { useEffect, useState } from "react";
import { Button } from "@/components/ui/Button";
import { Dialog } from "@/components/ui/Dialog";
import { Textarea } from "@/components/ui/Textarea";
import { formatNumber } from "@/lib/format";

export const REOPEN_NOTE_MIN = 3;
export const REOPEN_NOTE_MAX = 2000;

export interface ReopenTaskDialogProps {
  open: boolean;
  /** Human-readable card reference, e.g. "#42 Fix login". */
  cardLabel?: string;
  /** The cancellation record the reopen will keep in history. */
  cancelReason?: string;
  pending?: boolean;
  error?: string | null;
  onClose: () => void;
  onConfirm: (note: string) => void;
}

/**
 * Note-required confirmation dialog for reopening a cancelled card. The
 * server is the authority on validation; the local check only disables
 * submission early and mirrors the same 3-2000 character bounds.
 */
export function ReopenTaskDialog({
  open,
  cardLabel,
  cancelReason,
  pending = false,
  error = null,
  onClose,
  onConfirm,
}: ReopenTaskDialogProps) {
  const [note, setNote] = useState("");

  useEffect(() => {
    if (open) setNote("");
  }, [open]);

  const trimmed = note.trim();
  const valid = trimmed.length >= REOPEN_NOTE_MIN && trimmed.length <= REOPEN_NOTE_MAX;

  return (
    <Dialog open={open} onClose={onClose} title={`Reopen ${cardLabel ?? "card"}`}>
      <div className="space-y-3">
        <p className="text-xs leading-relaxed text-slate-400">
          The card returns to active work. The note is recorded in history together with the original
          cancellation record, and a system comment keeps the reason visible.
        </p>
        {cancelReason ? (
          <div className="rounded-md border border-red-900/60 bg-red-950/30 px-3 py-2 text-[11px] text-red-200">
            <span className="font-medium">Cancellation reason: </span>
            {cancelReason}
          </div>
        ) : null}
        <Textarea
          rows={3}
          value={note}
          maxLength={REOPEN_NOTE_MAX}
          placeholder="Why is this card being reopened?"
          aria-label="Reopen note"
          data-autofocus
          onChange={(event) => setNote(event.target.value)}
        />
        <div className="flex items-center justify-between gap-3">
          <span className={trimmed.length > 0 && !valid ? "text-[11px] text-red-400" : "text-[11px] text-slate-500"}>
            {formatNumber(trimmed.length)}/{formatNumber(REOPEN_NOTE_MAX)} · at least {formatNumber(REOPEN_NOTE_MIN)} characters
          </span>
          <div className="flex gap-2">
            <Button size="sm" variant="ghost" disabled={pending} onClick={onClose}>
              Keep cancelled
            </Button>
            <Button size="sm" disabled={!valid || pending} onClick={() => onConfirm(trimmed)}>
              {pending ? "Reopening..." : "Reopen card"}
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
