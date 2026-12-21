import { DragEvent, KeyboardEvent } from "react";
import { Card } from "@/lib/api";
import { Badge, priorityVariant } from "@/components/ui/Badge";
import { cn } from "@/components/ui/cn";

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
  assigneeNames: string[];
  dragging: boolean;
  onOpen: (cardId: string) => void;
  onDragStart: (event: DragEvent<HTMLDivElement>, cardId: string) => void;
  onDragEnd: () => void;
  onKeyboardMove: (card: Card, direction: KeyboardMoveDirection) => void;
}

export function BoardCard({
  card,
  assigneeNames,
  dragging,
  onOpen,
  onDragStart,
  onDragEnd,
  onKeyboardMove,
}: BoardCardProps) {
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
      aria-label={`Task #${card.number}: ${card.title}. ${card.state_key}.`}
      aria-describedby="board-card-help"
      aria-keyshortcuts="Enter M ArrowLeft ArrowRight"
      title="Drag to move, or focus and press M"
      onKeyDown={handleKeyDown}
      onDragStart={(event) => onDragStart(event, card.id)}
      onDragEnd={onDragEnd}
      onClick={() => onOpen(card.id)}
      className={cn(
        "cursor-grab rounded border border-slate-800 bg-slate-900 p-3 shadow-sm transition-colors hover:border-slate-600 active:cursor-grabbing",
        "focus:outline-none focus-visible:border-indigo-500 focus-visible:ring-2 focus-visible:ring-indigo-500/60",
        dragging && "opacity-40",
      )}
    >
      <div className="flex items-center justify-between gap-2 border-b border-dotted border-slate-700 pb-1.5">
        <span className="font-mono text-[10px] uppercase tracking-wide text-slate-500">#{card.number}</span>
        <div className="flex items-center gap-1">
          <Badge variant="indigo">{card.type_key}</Badge>
          {card.priority ? <Badge variant={priorityVariant(card.priority)}>{card.priority}</Badge> : null}
        </div>
      </div>
      <p className="mt-2 line-clamp-3 text-[13px] font-medium leading-5 text-slate-100">{card.title}</p>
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
