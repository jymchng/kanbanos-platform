import { DragEvent, KeyboardEvent, MouseEvent, memo, useMemo, useState } from "react";
import { Card } from "@/lib/api";
import { Badge, priorityVariant } from "@/components/ui/Badge";
import { cn } from "@/components/ui/cn";
import { recordCardRender } from "@/lib/renderStats";

export type KeyboardMoveDirection = "menu" | "next" | "previous";

function formatDate(iso?: string | null): string {
  if (!iso) return "";
  const date = new Date(iso);
  return Number.isNaN(date.getTime()) ? "" : date.toLocaleDateString();
}

function isOverdue(iso?: string | null): boolean {
  if (!iso) return false;
  const date = new Date(iso).getTime();
  return !Number.isNaN(date) && date < Date.now();
}

function initialsOf(name: string): string {
  const parts = name.trim().split(/\s+/).filter(Boolean);
  if (parts.length === 0) return "?";
  return (
    parts
      .slice(0, 2)
      .map((part) => part.charAt(0).toUpperCase())
      .join("") || "?"
  );
}

export interface BoardCardProps {
  card: Card;
  /** Stable id → display name map; kept as a map so card props stay referentially stable. */
  nameById: ReadonlyMap<string, string>;
  dragging: boolean;
  selected?: boolean;
  /** The event is passed so the board can treat shift/ctrl/meta clicks as selection. */
  onOpen: (cardId: string, event?: MouseEvent<HTMLDivElement>) => void;
  onDragStart: (event: DragEvent<HTMLDivElement>, cardId: string) => void;
  onDragEnd: () => void;
  onKeyboardMove: (card: Card, direction: KeyboardMoveDirection) => void;
  onCancel: (card: Card) => void;
}

function BoardCardComponent({
  card,
  nameById,
  dragging,
  selected = false,
  onOpen,
  onDragStart,
  onDragEnd,
  onKeyboardMove,
  onCancel,
}: BoardCardProps) {
  const [menuOpen, setMenuOpen] = useState(false);
  const isCancelled = Boolean(card.cancelled_at);
  const assigneeNames = useMemo(
    () => (card.assignee_ids ?? []).map((id) => nameById.get(id) ?? id),
    [card.assignee_ids, nameById],
  );

  if (import.meta.env.DEV) recordCardRender(card.id);

  const handleKeyDown = (event: KeyboardEvent<HTMLDivElement>) => {
    if (event.target !== event.currentTarget) return;
    switch (event.key) {
      case "Enter":
        event.preventDefault();
        onOpen(card.id);
        break;
      case "m":
      case "M":
        event.preventDefault();
        onKeyboardMove(card, "menu");
        break;
      case "ArrowRight":
        event.preventDefault();
        onKeyboardMove(card, "next");
        break;
      case "ArrowLeft":
        event.preventDefault();
        onKeyboardMove(card, "previous");
        break;
      default:
        break;
    }
  };

  return (
    <div
      draggable
      tabIndex={0}
      data-card-id={card.id}
      role="button"
      aria-roledescription="draggable card"
      aria-label={`Task #${card.number}: ${card.title}. ${card.state_key}.${isCancelled ? " Cancelled." : ""}`}
      aria-describedby="board-card-help"
      aria-keyshortcuts="Enter M ArrowLeft ArrowRight"
      title="Drag to move, or focus and press M"
      onKeyDown={handleKeyDown}
      onDragStart={(event) => onDragStart(event, card.id)}
      onDragEnd={onDragEnd}
      onClick={(event) => onOpen(card.id, event)}
      aria-pressed={selected}
      className={cn(
        "cursor-grab rounded border p-3 shadow-sm transition-colors hover:border-slate-600 active:cursor-grabbing",
        isCancelled ? "border-red-900/70 bg-red-950/20" : "border-slate-800 bg-slate-900",
        "focus:outline-none focus-visible:border-indigo-500 focus-visible:ring-2 focus-visible:ring-indigo-500/60",
        selected && "border-indigo-500 bg-indigo-950/40 ring-1 ring-indigo-500/60",
        dragging && "opacity-40",
      )}
    >
      <div className="flex items-start justify-between gap-2 border-b border-dotted border-slate-700 pb-1.5">
        <span className="font-mono text-[10px] uppercase tracking-wide text-slate-500">#{card.number}</span>
        <div className="flex min-w-0 flex-wrap items-center justify-end gap-1">
          <Badge variant="indigo">{card.type_key}</Badge>
          {card.priority ? <Badge variant={priorityVariant(card.priority)}>{card.priority}</Badge> : null}
          {isCancelled ? (
            <Badge variant="red" title={card.cancel_reason}>
              cancelled
            </Badge>
          ) : null}
          <div className="relative">
            <button
              type="button"
              aria-label={`Card menu for #${card.number}`}
              aria-haspopup="menu"
              aria-expanded={menuOpen}
              onClick={(event) => {
                event.stopPropagation();
                setMenuOpen((open) => !open);
              }}
              onMouseDown={(event) => event.stopPropagation()}
              onKeyDown={(event) => event.stopPropagation()}
              className="rounded p-0.5 text-slate-500 hover:bg-slate-800 hover:text-slate-200"
            >
              <svg viewBox="0 0 20 20" fill="currentColor" className="h-4 w-4" aria-hidden="true">
                <circle cx="4" cy="10" r="1.6" />
                <circle cx="10" cy="10" r="1.6" />
                <circle cx="16" cy="10" r="1.6" />
              </svg>
            </button>
            {menuOpen ? (
              <>
                <div
                  className="fixed inset-0 z-10"
                  onClick={(event) => {
                    event.stopPropagation();
                    setMenuOpen(false);
                  }}
                />
                <div
                  role="menu"
                  aria-label={`Actions for card #${card.number}`}
                  className="absolute right-0 top-6 z-20 w-36 rounded-md border border-slate-700 bg-slate-900 py-1 shadow-xl"
                >
                  <button
                    type="button"
                    role="menuitem"
                    className="block w-full px-3 py-1.5 text-left text-xs text-red-300 hover:bg-slate-800"
                    onClick={(event) => {
                      event.stopPropagation();
                      setMenuOpen(false);
                      onCancel(card);
                    }}
                  >
                    Cancel card
                  </button>
                </div>
              </>
            ) : null}
          </div>
        </div>
      </div>
      <p className="mt-2 line-clamp-3 break-words text-[13px] font-medium leading-5 text-slate-100">{card.title}</p>
      {isCancelled && card.cancel_reason ? (
        <p className="mt-1.5 line-clamp-2 break-words text-[11px] italic text-red-300/80">{card.cancel_reason}</p>
      ) : null}
      {(card.tags ?? []).length > 0 ? (
        <div className="mt-2 flex flex-wrap gap-1">
          {(card.tags ?? []).map((tag) => (
            <Badge key={tag} variant="slate">
              {tag}
            </Badge>
          ))}
        </div>
      ) : null}
      <div className="mt-2.5 flex items-center justify-between">
        <div className="flex -space-x-1.5">
          {assigneeNames.map((name, index) => (
            <span
              key={`${card.id}-${index}`}
              title={name}
              className="flex h-6 w-6 items-center justify-center rounded-full border border-slate-700 bg-slate-800 text-[10px] font-semibold text-slate-300"
            >
              {initialsOf(name)}
            </span>
          ))}
          {card.agent_id ? (
            <span
              title={`Agent: ${card.agent_id}`}
              className="flex h-6 w-6 items-center justify-center rounded-full border border-purple-800/60 bg-purple-500/20 text-[10px] font-semibold text-purple-300"
            >
              A
            </span>
          ) : null}
        </div>
        {card.due_date ? (
          <span className={cn("text-xs", isOverdue(card.due_date) ? "text-red-400" : "text-slate-500")}>
            {formatDate(card.due_date)}
          </span>
        ) : null}
      </div>
    </div>
  );
}

/**
 * Memoized so a board update that touches one task does not re-render the
 * other cards. All props are referentially stable: the card object comes from
 * React Query's structural sharing, `nameById` is memoized by the board, and
 * the callbacks are wrapped in `useEvent`/`useCallback`.
 */
export const BoardCard = memo(BoardCardComponent);
