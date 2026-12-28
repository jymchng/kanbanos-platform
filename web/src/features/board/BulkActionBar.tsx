import { useRef, useState } from "react";
import { Button } from "@/components/ui/Button";
import { Input } from "@/components/ui/Input";
import { Select } from "@/components/ui/Select";
import { cn } from "@/components/ui/cn";
import { formatNumber } from "@/lib/format";
import { AssigneePicker } from "./AssigneePicker";
import type { BulkOutcome } from "./bulkActions";

export interface BulkStateOption {
  key: string;
  label: string;
}

export interface BulkActionBarProps {
  selectedCount: number;
  stateOptions: BulkStateOption[];
  pending: boolean;
  outcomes: BulkOutcome[];
  onMove: (toState: string) => void;
  onAssign: (assigneeIds: string[]) => void;
  onTag: (tag: string) => void;
  onArchive: () => void;
  /** True when none of the caller's roles grants archiving. */
  archiveNotGranted?: boolean;
  onCancel: (reason: string) => void;
  onClear: () => void;
}

/** Sticky toolbar for the board's multi-select mode plus its per-card results. */
export function BulkActionBar({
  selectedCount,
  stateOptions,
  pending,
  outcomes,
  onMove,
  onAssign,
  onTag,
  onArchive,
  archiveNotGranted = false,
  onCancel,
  onClear,
}: BulkActionBarProps) {
  const [moveTo, setMoveTo] = useState("");
  const [assigning, setAssigning] = useState(false);
  const assignRef = useRef<HTMLButtonElement>(null);
  const [tag, setTag] = useState("");
  const [cancelReason, setCancelReason] = useState("");

  if (selectedCount === 0 && outcomes.length === 0) return null;
  const succeeded = outcomes.filter((outcome) => outcome.ok).length;
  const failed = outcomes.length - succeeded;

  return (
    <section
      aria-label="Bulk card actions"
      className="border-b border-slate-800 bg-slate-950/80 px-3 py-2 md:px-4"
    >
      <div className="flex flex-wrap items-center gap-2">
        <span className="font-mono text-[11px] uppercase tracking-label text-indigo-300">
          {formatNumber(selectedCount)} selected
        </span>

        <Select
          aria-label="Move selected cards to state"
          className="w-40"
          value={moveTo}
          onChange={(event) => setMoveTo(event.target.value)}
          disabled={pending || stateOptions.length === 0}
        >
          <option value="">Move to…</option>
          {stateOptions.map((option) => (
            <option key={option.key} value={option.key}>
              {option.label}
            </option>
          ))}
        </Select>
        <Button size="sm" variant="outline" disabled={pending || !moveTo} onClick={() => onMove(moveTo)}>
          Move
        </Button>

        <Button
          ref={assignRef}
          size="sm"
          variant="outline"
          aria-expanded={assigning}
          onClick={() => setAssigning((open) => !open)}
        >
          Assign to…
        </Button>
        {assigning ? (
          // Next to its button for the keyboard, but on a line of its own.
          <div className="order-last basis-full">
            <AssigneePicker
              open
              selectedIds={[]}
              onToggle={(id) => {
                if (pending) return;
                onAssign([id]);
                setAssigning(false);
                assignRef.current?.focus();
              }}
            />
          </div>
        ) : null}

        <Input
          aria-label="Tag to add"
          className="w-32"
          placeholder="Tag"
          value={tag}
          onChange={(event) => setTag(event.target.value)}
        />
        <Button
          size="sm"
          variant="outline"
          disabled={pending || !tag.trim()}
          onClick={() => {
            onTag(tag.trim());
            setTag("");
          }}
        >
          Tag
        </Button>

        <Button
          size="sm"
          variant="outline"
          disabled={pending}
          aria-describedby={archiveNotGranted ? "bulk-archive-note" : undefined}
          onClick={onArchive}
        >
          Archive
        </Button>
        {archiveNotGranted ? (
          <span id="bulk-archive-note" className="text-[11px] text-amber-300">
            Your role does not include archiving
          </span>
        ) : null}

        <Input
          aria-label="Cancel reason"
          className="w-40"
          placeholder="Cancel reason"
          value={cancelReason}
          onChange={(event) => setCancelReason(event.target.value)}
        />
        <Button
          size="sm"
          variant="destructive"
          disabled={pending || cancelReason.trim().length < 3}
          onClick={() => {
            onCancel(cancelReason.trim());
            setCancelReason("");
          }}
        >
          Cancel
        </Button>

        <Button size="sm" variant="ghost" className="ml-auto" onClick={onClear} disabled={pending}>
          Clear selection
        </Button>
      </div>

      {outcomes.length > 0 ? (
        <div className="mt-2 border-t border-slate-800 pt-2">
          <p
            role="status"
            className={cn(
              "font-mono text-[10px] uppercase tracking-wide",
              failed > 0 ? "text-amber-300" : "text-emerald-300",
            )}
          >
            {formatNumber(succeeded)} succeeded{failed > 0 ? ` · ${formatNumber(failed)} failed` : ""}
          </p>
          <ul aria-label="Bulk action results" className="mt-1 max-h-28 overflow-y-auto">
            {outcomes.map((outcome) => (
              <li
                key={outcome.cardId}
                className={cn(
                  "flex items-baseline gap-2 py-0.5 text-[11px]",
                  outcome.ok ? "text-slate-400" : "text-red-300",
                )}
              >
                <span aria-hidden="true">{outcome.ok ? "✓" : "✗"}</span>
                <span className="font-mono text-slate-500">#{outcome.number}</span>
                <span className="min-w-0 truncate">{outcome.ok ? (outcome.note ?? "done") : outcome.error}</span>
              </li>
            ))}
          </ul>
        </div>
      ) : null}
    </section>
  );
}
