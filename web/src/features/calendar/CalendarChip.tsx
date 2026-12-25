import { DragEvent, KeyboardEvent } from "react";
import type { Card } from "@/lib/api";
import { cn } from "@/components/ui/cn";
import { formatDate, formatTime } from "@/lib/format";
import { addDays, combineDueDate, isOverdue, parseDueDate, startOfDay } from "./calendarUtils";

const PRIORITY_BORDER: Record<string, string> = {
  critical: "border-l-red-500",
  high: "border-l-amber-500",
  medium: "border-l-sky-500",
  low: "border-l-slate-500",
};

const PRIORITY_DOT: Record<string, string> = {
  critical: "bg-red-500",
  high: "bg-amber-500",
  medium: "bg-sky-500",
  low: "bg-slate-500",
};

export function priorityDotClass(priority?: string): string {
  return PRIORITY_DOT[(priority ?? "").toLowerCase()] ?? "bg-indigo-500";
}

/**
 * Shape cue for the compact month dots. In grayscale the medium (sky) and low
 * (slate) dots have nearly identical luminance, so colour alone cannot tell
 * them apart; circle / square / diamond / ringed circle can.
 */
const PRIORITY_SHAPE: Record<string, string> = {
  critical: "rounded-full",
  high: "rounded-none",
  medium: "rotate-45",
  low: "rounded-full ring-1 ring-slate-950",
};

export function priorityShapeClass(priority?: string): string {
  return PRIORITY_SHAPE[(priority ?? "").toLowerCase()] ?? "rounded-full";
}

export interface CalendarChipProps {
  card: Card;
  assigneeName?: string;
  /** Larger layout for week columns and the agenda. */
  showMeta?: boolean;
  dragging?: boolean;
  pending?: boolean;
  className?: string;
  onOpen: (cardId: string) => void;
  onReschedule: (card: Card, dueDate: string | null) => void;
  onDragStart: (event: DragEvent<HTMLButtonElement>, cardId: string) => void;
  onDragEnd: () => void;
}

/**
 * A task pill in the calendar. Drag it onto a day to reschedule it; from the
 * keyboard, Alt+Arrow moves it a day (up/down: a week) and Alt+Backspace clears
 * its due date.
 */
export function CalendarChip({
  card,
  assigneeName,
  showMeta = false,
  dragging = false,
  pending = false,
  className,
  onOpen,
  onReschedule,
  onDragStart,
  onDragEnd,
}: CalendarChipProps) {
  const due = parseDueDate(card.due_date);

  const handleKeyDown = (event: KeyboardEvent<HTMLButtonElement>) => {
    if (!event.altKey) return;
    const base = due ?? startOfDay(new Date());
    switch (event.key) {
      case "ArrowRight":
        onReschedule(card, combineDueDate(due ? addDays(base, 1) : base, due));
        break;
      case "ArrowLeft":
        onReschedule(card, combineDueDate(addDays(base, -1), due));
        break;
      case "ArrowDown":
        onReschedule(card, combineDueDate(addDays(base, 7), due));
        break;
      case "ArrowUp":
        onReschedule(card, combineDueDate(addDays(base, -7), due));
        break;
      case "Backspace":
      case "Delete":
        onReschedule(card, null);
        break;
      default:
        return;
    }
    event.preventDefault();
    event.stopPropagation();
  };

  const detail = [
    card.priority ? card.priority : null,
    card.state_key,
    due ? formatTime(due, { hour: "2-digit", minute: "2-digit" }) : null,
    assigneeName ? assigneeName : null,
  ].filter(Boolean);

  return (
    <button
      type="button"
      draggable
      data-card-id={card.id}
      onClick={(event) => {
        event.stopPropagation();
        onOpen(card.id);
      }}
      onDragStart={(event) => onDragStart(event, card.id)}
      onDragEnd={onDragEnd}
      onKeyDown={handleKeyDown}
      aria-label={`Task #${card.number}: ${card.title}. Due ${
        due ? formatDate(due) : "not set"
      }. ${detail.join(", ")}`}
      aria-keyshortcuts="Alt+ArrowLeft Alt+ArrowRight Alt+ArrowUp Alt+ArrowDown Alt+Backspace"
      title={`#${card.number} ${card.title}${
        due ? ` · due ${formatDate(due)}` : " · no due date"
      } · drag to reschedule, or Alt+Arrow`}
      className={cn(
        "group flex w-full cursor-grab flex-col gap-0.5 rounded border border-l-2 border-slate-700/60 bg-slate-800/80 px-1.5 py-0.5 text-left text-[11px] leading-4 text-slate-200",
        "hover:border-slate-600 hover:bg-slate-700 active:cursor-grabbing",
        "focus:outline-none focus-visible:ring-2 focus-visible:ring-indigo-500",
        PRIORITY_BORDER[(card.priority ?? "").toLowerCase()] ?? "border-l-indigo-500",
        due && isOverdue(due) ? "text-red-300" : null,
        dragging ? "opacity-40" : null,
        pending ? "animate-pulse opacity-60" : null,
        className,
      )}
    >
      <span className="flex w-full items-center gap-1">
        <span className="shrink-0 text-[10px] text-slate-500">#{card.number}</span>
        <span className="truncate">{card.title}</span>
      </span>
      {showMeta && detail.length > 0 ? (
        <span className="flex w-full items-center gap-1 truncate text-[10px] text-slate-500">
          {detail.join(" · ")}
        </span>
      ) : null}
    </button>
  );
}
