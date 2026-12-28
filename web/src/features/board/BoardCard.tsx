import {
  DragEvent,
  FocusEvent,
  FormEvent,
  KeyboardEvent,
  MouseEvent as ReactMouseEvent,
  memo,
  useCallback,
  useEffect,
  useMemo,
  useRef,
  useState,
} from "react";
import { Card } from "@/lib/api";
import { formatDate } from "@/lib/format";
import { useLocale } from "@/lib/locale";
import { Badge, BadgeVariant, priorityVariant } from "@/components/ui/Badge";
import { cn } from "@/components/ui/cn";
import { recordCardRender } from "@/lib/renderStats";
import { usePrefetchOnIntent } from "@/lib/usePrefetchOnIntent";
import type { QuickEditPatch } from "./useQuickEditCard";
import { agingInfo, AgingThresholds, DEFAULT_AGING_THRESHOLDS } from "./aging";
import { BOARD_CARD_ARIA_KEYSHORTCUTS, BOARD_CARD_HELP } from "./boardCardShortcuts";

export type KeyboardMoveDirection = "menu" | "next" | "previous";


const PRIORITIES = ["critical", "high", "medium", "low"];


/** yyyy-mm-dd for <input type="date">, using the same local date the card shows. */
function formatDateInput(iso?: string | null): string {
  if (!iso) return "";
  const date = new Date(iso);
  if (Number.isNaN(date.getTime())) return "";
  const month = String(date.getMonth() + 1).padStart(2, "0");
  const day = String(date.getDate()).padStart(2, "0");
  return `${date.getFullYear()}-${month}-${day}`;
}

/** Local midnight of the picked day, so the card still shows that day. */
function dateInputToISO(value: string): string {
  const [year, month, day] = value.split("-").map(Number);
  return new Date(year, month - 1, day).toISOString();
}

function isOverdue(iso?: string | null): boolean {
  if (!iso) return false;
  const date = new Date(iso).getTime();
  return !Number.isNaN(date) && date < Date.now();
}

function agingVariant(bucket: "fresh" | "warn" | "stale" | "critical"): BadgeVariant {
  switch (bucket) {
    case "warn":
      return "amber";
    case "stale":
    case "critical":
      return "red";
    default:
      return "slate";
  }
}

function initialsOf(name: string): string {  const parts = name.trim().split(/\s+/).filter(Boolean);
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
  onOpen: (cardId: string, event?: ReactMouseEvent<HTMLDivElement>) => void;
  onDragStart: (event: DragEvent<HTMLDivElement>, cardId: string) => void;
  onDragEnd: () => void;
  onKeyboardMove: (card: Card, direction: KeyboardMoveDirection) => void;
  onCancel: (card: Card) => void;
  onAssign?: (card: Card) => void;
  onQuickEdit: (card: Card, patch: QuickEditPatch) => void;
  /** Warm the task drawer's data when the card is hovered or focused. */
  onIntentPrefetch?: (cardId: string) => void;
  agingThresholds?: AgingThresholds;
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
  onAssign,
  onQuickEdit,
  onIntentPrefetch,
  agingThresholds = DEFAULT_AGING_THRESHOLDS,
}: BoardCardProps) {
  const locale = useLocale();
  const prefetch = useCallback(() => onIntentPrefetch?.(card.id), [onIntentPrefetch, card.id]);
  const intent = usePrefetchOnIntent(prefetch, { enabled: Boolean(onIntentPrefetch) });
  const [menuOpen, setMenuOpen] = useState(false);
  const [draft, setDraft] = useState<{ title: string; priority: string; dueDate: string } | null>(null);
  const [editError, setEditError] = useState<string | null>(null);
  const titleRef = useRef<HTMLInputElement | null>(null);
  const cardRef = useRef<HTMLDivElement | null>(null);
  const restoreFocus = useRef(false);
  const priorityRef = useRef<HTMLSelectElement | null>(null);
  const dueRef = useRef<HTMLInputElement | null>(null);
  const clickTimer = useRef<number | null>(null);
  const escapeRef = useRef(false);
  const menuButtonRef = useRef<HTMLButtonElement | null>(null);
  const menuRef = useRef<HTMLDivElement | null>(null);
  const editing = draft !== null;
  const isCancelled = Boolean(card.cancelled_at);
  const assigneeNames = useMemo(
    () => (card.assignee_ids ?? []).map((id) => nameById.get(id) ?? id),
    [card.assignee_ids, nameById],
  );
  const aging = useMemo(
    () => agingInfo(card.state_entered_at, Date.now(), card.state_key, agingThresholds),
    // The labels are formatted in the current locale.
    // eslint-disable-next-line react-hooks/exhaustive-deps
    [card.state_entered_at, card.state_key, agingThresholds, locale],
  );

  useEffect(
    () => () => {
      if (clickTimer.current !== null) window.clearTimeout(clickTimer.current);
    },
    [],
  );

  if (import.meta.env.DEV) recordCardRender(card.id);

  const startEdit = (field: "title" | "priority" | "due" = "title") => {
    if (clickTimer.current !== null) {
      window.clearTimeout(clickTimer.current);
      clickTimer.current = null;
    }
    escapeRef.current = false;
    setEditError(null);
    setDraft({
      title: card.title,
      priority: card.priority ?? "",
      dueDate: formatDateInput(card.due_date),
    });
    // The form mounts on the next render; focus the field the gesture named.
    window.setTimeout(() => {
      if (field === "title") titleRef.current?.focus();
      else if (field === "priority") priorityRef.current?.focus();
      else dueRef.current?.focus();
    }, 0);
  };

  // A menu opened from the keyboard should hand focus to its first item,
  // and Escape should give it back to the trigger.
  useEffect(() => {
    if (!menuOpen) return;
    menuRef.current?.querySelector<HTMLElement>('[role="menuitem"]')?.focus();
  }, [menuOpen]);

  const closeMenu = () => {
    setMenuOpen(false);
    menuButtonRef.current?.focus();
  };

  const menuActions: Array<{ label: string; run: () => void; danger?: boolean }> = [
    { label: "Open", run: () => onOpen(card.id) },
    { label: "Move…", run: () => onKeyboardMove(card, "menu") },
  ];
  if (onAssign) menuActions.push({ label: "Assign…", run: () => onAssign(card) });
  menuActions.push({ label: "Cancel card", run: () => onCancel(card), danger: true });

  const handleMenuKeyDown = (event: React.KeyboardEvent<HTMLDivElement>) => {
    const items = [...(menuRef.current?.querySelectorAll<HTMLElement>('[role="menuitem"]') ?? [])];
    if (event.key === "Escape") {
      event.preventDefault();
      event.stopPropagation();
      closeMenu();
      return;
    }
    if (items.length === 0) return;
    const index = items.indexOf(document.activeElement as HTMLElement);
    if (event.key === "ArrowDown") {
      event.preventDefault();
      items[(index + 1) % items.length].focus();
    } else if (event.key === "ArrowUp") {
      event.preventDefault();
      items[(index - 1 + items.length) % items.length].focus();
    } else if (event.key === "Home") {
      event.preventDefault();
      items[0].focus();
    } else if (event.key === "End") {
      event.preventDefault();
      items[items.length - 1].focus();
    }
  };
  // Return keyboard focus to the card when the editor closes on purpose
  // (Escape or Enter). A blur-save must not steal focus from the next target.
  useEffect(() => {
    if (draft !== null || !restoreFocus.current) return;
    restoreFocus.current = false;
    cardRef.current?.focus();
  }, [draft]);

  const cancelEdit = () => {
    escapeRef.current = true;
    restoreFocus.current = true;
    setDraft(null);
    setEditError(null);
  };

  const saveEdit = (restore = false) => {
    if (!draft) return;
    const title = draft.title.trim();
    if (!title) {
      setEditError("Title is required");
      titleRef.current?.focus();
      return;
    }
    const patch: QuickEditPatch = {};
    if (title !== card.title) patch.title = title;
    if (draft.priority !== (card.priority ?? "") && draft.priority) patch.priority = draft.priority;
    const currentDue = formatDateInput(card.due_date);
    if (draft.dueDate !== currentDue) {
      if (draft.dueDate) patch.due_date = dateInputToISO(draft.dueDate);
      else patch.clearDueDate = true;
    }
    if (Object.keys(patch).length === 0) {
      cancelEdit();
      return;
    }
    onQuickEdit(card, patch);
    restoreFocus.current = restore;
    setDraft(null);
    setEditError(null);
  };

  const handleFormSubmit = (event: FormEvent<HTMLFormElement>) => {
    event.preventDefault();
    saveEdit(true);
  };

  const handleFormBlur = (event: FocusEvent<HTMLFormElement>) => {
    if (escapeRef.current) {
      escapeRef.current = false;
      return;
    }
    const next = event.relatedTarget as Node | null;
    if (next && event.currentTarget.contains(next)) return;
    saveEdit();
  };

  const handleFormKeyDown = (event: KeyboardEvent<HTMLFormElement>) => {
    if (event.key !== "Escape") return;
    event.preventDefault();
    event.stopPropagation();
    cancelEdit();
  };

  const handleClick = (event: ReactMouseEvent<HTMLDivElement>) => {
    if (editing) return;
    if (event.shiftKey || event.ctrlKey || event.metaKey) {
      // Selection is immediate; it must not wait for the double-click timer.
      if (clickTimer.current !== null) {
        window.clearTimeout(clickTimer.current);
        clickTimer.current = null;
      }
      onOpen(card.id, event);
      return;
    }
    if (clickTimer.current !== null) window.clearTimeout(clickTimer.current);
    // A double click starts the inline editor; delaying the open lets the
    // second click cancel this timer instead of opening the drawer first.
    clickTimer.current = window.setTimeout(() => {
      clickTimer.current = null;
      onOpen(card.id);
    }, 220);
  };

  const handleDoubleClick = (event: ReactMouseEvent<HTMLDivElement>) => {
    if ((event.target as HTMLElement).closest("button, input, select, a")) return;
    event.preventDefault();
    startEdit("title");
  };

  const handleKeyDown = (event: KeyboardEvent<HTMLDivElement>) => {
    if (event.target !== event.currentTarget || editing) return;
    switch (event.key) {
      case "Enter":
      case "e":
      case "E":
        event.preventDefault();
        startEdit("title");
        break;
      case "p":
      case "P":
        event.preventDefault();
        startEdit("priority");
        break;
      case "d":
      case "D":
        event.preventDefault();
        startEdit("due");
        break;
      case "o":
      case "O":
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
      ref={cardRef}
      draggable
      tabIndex={0}
      data-card-id={card.id}
      role="group"
      aria-roledescription="draggable card"
      aria-label={`Task #${card.number}: ${card.title}. ${card.state_key}.${isCancelled ? " Cancelled." : ""}${selected ? " Selected." : ""}`}
      aria-describedby="board-card-help"
      aria-keyshortcuts={BOARD_CARD_ARIA_KEYSHORTCUTS}
      title={`Drag to move. ${BOARD_CARD_HELP}`}
      onKeyDown={handleKeyDown}
      {...intent}
      onDragStart={(event) => onDragStart(event, card.id)}
      onDragEnd={onDragEnd}
      onClick={handleClick}
      onDoubleClick={handleDoubleClick}
      className={cn(
        "cursor-grab rounded border p-3 shadow-sm transition-colors hover:border-slate-600 active:cursor-grabbing",
        isCancelled ? "border-red-900/70 bg-red-950/20" : "border-slate-800 bg-slate-900",
        "focus:outline-none focus-visible:border-indigo-500 focus-visible:ring-2 focus-visible:ring-indigo-500/60",
        selected && "border-indigo-500 bg-indigo-950/40 ring-1 ring-indigo-500/60",
        dragging && "opacity-40",
      )}
    >
      <div className="flex items-start justify-between gap-2 border-b border-dotted border-slate-700 pb-1.5">
        <div className="flex min-w-0 items-center gap-1">
          <span className="font-mono text-[10px] uppercase tracking-wide text-slate-500">#{card.number}</span>
          {aging ? (
            <Badge variant={agingVariant(aging.bucket)} title={aging.tooltip} aria-label={aging.tooltip}>
              {aging.label}
            </Badge>
          ) : null}
        </div>
        <div className="flex min-w-0 flex-wrap items-center justify-end gap-1">
          <Badge variant="indigo">{card.type_key}</Badge>
          {card.priority ? (
            <span
              title="Double-click to edit priority"
              onDoubleClick={(event) => {
                event.stopPropagation();
                startEdit("priority");
              }}
            >
              <Badge variant={priorityVariant(card.priority)}>{card.priority}</Badge>
            </span>
          ) : null}
          {isCancelled ? (
            <Badge variant="red" title={card.cancel_reason}>
              cancelled
            </Badge>
          ) : null}
          {card.blocked ? (
            <Badge variant="amber" title="An unfinished dependency still blocks this card">
              blocked
            </Badge>
          ) : null}
          <div className="relative">
            <button
              ref={menuButtonRef}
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
              className="flex h-6 w-6 items-center justify-center rounded text-slate-500 hover:bg-slate-800 hover:text-slate-200"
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
                  ref={menuRef}
                  role="menu"
                  aria-label={`Actions for card #${card.number}`}
                  onKeyDown={handleMenuKeyDown}
                  className="absolute end-0 top-6 z-20 w-36 rounded-md border border-slate-700 bg-slate-900 py-1 shadow-xl"
                >
                  {menuActions.map(({ label, run, danger }) => (
                    <button
                      key={label}
                      type="button"
                      role="menuitem"
                      className={cn(
                        "block w-full px-3 py-2 text-left text-xs hover:bg-slate-800",
                        danger ? "text-red-300" : "text-slate-200",
                      )}
                      onClick={(event) => {
                        event.stopPropagation();
                        // Focus returns to the trigger first, so a dialog
                        // opened here gives it back there when it closes.
                        closeMenu();
                        run();
                      }}
                    >
                      {label}
                    </button>
                  ))}
                </div>
              </>
            ) : null}
          </div>
        </div>
      </div>
      {editing ? (
        <form
          onSubmit={handleFormSubmit}
          onBlur={handleFormBlur}
          onKeyDown={handleFormKeyDown}
          onClick={(event) => event.stopPropagation()}
          className="mt-2 space-y-1.5"
        >
          <input
            ref={titleRef}
            aria-label="Card title"
            value={draft.title}
            onChange={(event) => setDraft({ ...draft, title: event.target.value })}
            className="w-full rounded border border-slate-700 bg-slate-950 px-1.5 py-1 text-xs text-slate-100 focus:border-indigo-500 focus:outline-none"
          />
          <div className="flex gap-1.5">
            <select
              ref={priorityRef}
              aria-label="Card priority"
              value={draft.priority}
              onChange={(event) => setDraft({ ...draft, priority: event.target.value })}
              className="min-w-0 flex-1 rounded border border-slate-700 bg-slate-950 px-1.5 py-1 text-xs text-slate-200 focus:border-indigo-500 focus:outline-none"
            >
              {draft.priority === "" ? <option value="">No priority</option> : null}
              {PRIORITIES.map((priority) => (
                <option key={priority} value={priority}>
                  {priority}
                </option>
              ))}
            </select>
            <input
              ref={dueRef}
              type="date"
              aria-label="Card due date"
              value={draft.dueDate}
              onChange={(event) => setDraft({ ...draft, dueDate: event.target.value })}
              className="min-w-0 flex-1 rounded border border-slate-700 bg-slate-950 px-1.5 py-1 text-xs text-slate-200 focus:border-indigo-500 focus:outline-none"
            />
          </div>
          {editError ? (
            <p role="alert" className="text-[10px] text-red-400">
              {editError}
            </p>
          ) : null}
          <div className="flex items-center gap-1.5">
            <button
              type="submit"
              className="rounded border border-indigo-700 bg-indigo-950 px-2 py-0.5 text-[10px] font-semibold uppercase tracking-wide text-indigo-200 hover:bg-indigo-900"
            >
              Save
            </button>
            <button
              type="button"
              onClick={cancelEdit}
              className="rounded border border-slate-700 px-2 py-0.5 text-[10px] uppercase tracking-wide text-slate-400 hover:bg-slate-800"
            >
              Cancel
            </button>
            <span className="text-[10px] text-slate-600">Enter saves · Esc cancels</span>
          </div>
        </form>
      ) : (
        <>
          <p
            dir="auto"
            className="mt-2 line-clamp-3 break-words text-[13px] font-medium leading-5 text-slate-100"
            title="Double-click to quick-edit"
            onDoubleClick={(event) => {
              event.stopPropagation();
              startEdit("title");
            }}
          >
            {card.title}
          </p>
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
          {card.agent_id && !card.assignee_ids?.includes(card.agent_id) ? (
            <span
              title={`Agent: ${card.agent_id}`}
              className="flex h-6 w-6 items-center justify-center rounded-full border border-purple-800/60 bg-purple-500/20 text-[10px] font-semibold text-purple-300"
            >
              A
            </span>
          ) : null}
        </div>
        {card.due_date ? (
          <span
            className={cn("text-xs", isOverdue(card.due_date) ? "text-red-400" : "text-slate-500")}
            title="Double-click to edit due date"
            onDoubleClick={(event) => {
              event.stopPropagation();
              startEdit("due");
            }}
          >
            {isOverdue(card.due_date) ? (
              <span className="mr-1 font-mono text-[10px] uppercase tracking-wide">overdue</span>
            ) : null}
            {formatDate(card.due_date)}
          </span>
        ) : (
          <button
            type="button"
            className="inline-flex min-h-6 items-center text-[10px] uppercase tracking-wide text-slate-600 hover:text-slate-400"
            onClick={(event) => {
              event.stopPropagation();
              startEdit("due");
            }}
          >
            Set due date
          </button>
        )}
      </div>
        </>
      )}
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
