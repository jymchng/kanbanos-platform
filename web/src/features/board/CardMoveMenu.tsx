import { useEffect, useRef } from "react";
import { Card, WorkflowTransition } from "@/lib/api";
import { Button } from "@/components/ui/Button";
import { Dialog } from "@/components/ui/Dialog";

export interface CardMoveMenuProps {
  card: Card | null;
  options: WorkflowTransition[];
  columnLabel: (state: string) => string | undefined;
  pending: boolean;
  onChoose: (transition: WorkflowTransition) => void;
  onClose: () => void;
}

/** Keyboard-friendly move menu: arrow keys move focus, Enter picks, Esc closes. */
export function CardMoveMenu({ card, options, columnLabel, pending, onChoose, onClose }: CardMoveMenuProps) {
  const open = card !== null;
  const itemRefs = useRef<Array<HTMLButtonElement | null>>([]);

  useEffect(() => {
    if (!open) return;
    const timer = window.setTimeout(() => itemRefs.current[0]?.focus(), 0);
    return () => window.clearTimeout(timer);
  }, [open, card?.id]);

  const focusAt = (index: number) => {
    if (options.length === 0) return;
    const next = ((index % options.length) + options.length) % options.length;
    itemRefs.current[next]?.focus();
  };

  return (
    <Dialog
      open={open}
      onClose={onClose}
      title={card ? `Move #${card.number} - ${card.title}` : "Move card"}
      widthClassName="max-w-sm"
    >
      {options.length === 0 ? (
        <p className="text-xs text-slate-500">No workflow moves are available from this card&apos;s state.</p>
      ) : (
        <div role="menu" aria-label="Move card to" className="flex flex-col gap-2">
          {options.map((transition, index) => (
            <Button
              key={transition.key}
              ref={(element) => {
                itemRefs.current[index] = element;
              }}
              role="menuitem"
              variant="outline"
              size="sm"
              className="justify-between"
              disabled={pending}
              title={
                transition.required_fields && transition.required_fields.length > 0
                  ? `Requires: ${transition.required_fields.join(", ")}`
                  : undefined
              }
              onKeyDown={(event) => {
                if (event.key === "ArrowDown" || event.key === "ArrowRight") {
                  event.preventDefault();
                  focusAt(index + 1);
                } else if (event.key === "ArrowUp" || event.key === "ArrowLeft") {
                  event.preventDefault();
                  focusAt(index - 1);
                } else if (event.key === "Home") {
                  event.preventDefault();
                  focusAt(0);
                } else if (event.key === "End") {
                  event.preventDefault();
                  focusAt(options.length - 1);
                }
              }}
              onClick={() => onChoose(transition)}
            >
              <span className="flex min-w-0 flex-col text-left">
                <span>{transition.label || transition.key}</span>
                {transition.automatic_actions && transition.automatic_actions.length > 0 ? (
                  <span className="text-[10px] font-normal normal-case tracking-normal text-slate-500">
                    after: {transition.automatic_actions.map((action) => action.type).join(" → ")}
                  </span>
                ) : null}
              </span>
              <span className="text-[10px] uppercase tracking-wide text-slate-500">
                {columnLabel(transition.to) ?? transition.to}
              </span>
            </Button>
          ))}
        </div>
      )}
    </Dialog>
  );
}
