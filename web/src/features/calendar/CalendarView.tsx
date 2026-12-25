import { DragEvent, KeyboardEvent, useEffect, useRef, useState } from "react";
import { useSearchParams } from "react-router-dom";
import type { Card } from "@/lib/api";
import { Badge } from "@/components/ui/Badge";
import { Button } from "@/components/ui/Button";
import { EmptyState } from "@/components/ui/EmptyState";
import { cn } from "@/components/ui/cn";
import { formatDateWith, formatNumber } from "@/lib/format";
import { CalendarChip, priorityDotClass, priorityShapeClass } from "./CalendarChip";
import {
  addDays,
  addMonths,
  chunk,
  combineDueDate,
  dayKey,
  formatDayLong,
  formatMonthTitle,
  formatWeekTitle,
  groupCardsByDay,
  isSameDay,
  monthMatrix,
  parseDayKey,
  parseDueDate,
  startOfDay,
  startOfWeek,
  weekDays,
  weekdayLabels,
} from "./calendarUtils";

type CalendarSpan = "month" | "week";

function useMediaQuery(query: string): boolean {
  const [matches, setMatches] = useState(
    () => typeof window !== "undefined" && window.matchMedia(query).matches,
  );
  useEffect(() => {
    const media = window.matchMedia(query);
    const onChange = () => setMatches(media.matches);
    onChange();
    media.addEventListener("change", onChange);
    return () => media.removeEventListener("change", onChange);
  }, [query]);
  return matches;
}

export interface CalendarViewProps {
  cards: Card[];
  assigneeNames: Map<string, string>;
  filtersActive: boolean;
  pendingCardId?: string | null;
  onOpenTask: (cardId: string) => void;
  onReschedule: (card: Card, dueDate: string | null) => void;
  onClearFilters: () => void;
}

/**
 * Month and week calendar of board cards by due date. The board page owns the
 * data and the reschedule mutation; this view only decides where a card is
 * dropped and renders optimistic state as it arrives.
 */
export function CalendarView({
  cards,
  assigneeNames,
  filtersActive,
  pendingCardId,
  onOpenTask,
  onReschedule,
  onClearFilters,
}: CalendarViewProps) {
  const [params, setParams] = useSearchParams();
  const span: CalendarSpan = params.get("span") === "week" ? "week" : "month";
  const anchor = parseDayKey(params.get("date")) ?? startOfDay(new Date());
  const today = startOfDay(new Date());

  const [rovingKey, setRovingKey] = useState(() => dayKey(today));
  const [dragOverKey, setDragOverKey] = useState<string | null>(null);
  const [draggingId, setDraggingId] = useState<string | null>(null);
  const [selectedKey, setSelectedKey] = useState<string | null>(null);
  const dayRefs = useRef(new Map<string, HTMLDivElement>());
  const pendingFocus = useRef<string | null>(null);
  const compact = useMediaQuery("(max-width: 767px)");

  const days = span === "month" ? monthMatrix(anchor) : weekDays(anchor);
  const scheduled = cards.filter((card) => parseDueDate(card.due_date));
  const unscheduled = cards.filter((card) => !parseDueDate(card.due_date));
  const byDay = groupCardsByDay(scheduled);
  const cardById = new Map(cards.map((card) => [card.id, card]));

  const rangeTitle = span === "month" ? formatMonthTitle(anchor) : formatWeekTitle(anchor);
  const rangeCount = days.reduce((sum, day) => sum + (byDay.get(dayKey(day))?.length ?? 0), 0);
  const effectiveRoving = days.some((day) => dayKey(day) === rovingKey)
    ? rovingKey
    : days.some((day) => isSameDay(day, today))
      ? dayKey(today)
      : dayKey(days[0]);
  const selectedDate = parseDayKey(selectedKey);

  useEffect(() => {
    const key = pendingFocus.current;
    if (!key) return;
    const element = dayRefs.current.get(key);
    if (element) element.focus();
    pendingFocus.current = null;
  });

  const focusAfterRender = (key: string) => {
    pendingFocus.current = key;
  };

  const setRange = (nextAnchor: Date, nextSpan: CalendarSpan = span) => {
    const next = new URLSearchParams(params);
    next.set("span", nextSpan);
    next.set("date", dayKey(nextAnchor));
    setParams(next, { replace: true });
    setSelectedKey(null);
  };

  const goToday = () => {
    setRovingKey(dayKey(today));
    setRange(today);
  };

  const step = (direction: -1 | 1) => {
    setRange(span === "month" ? addMonths(anchor, direction) : addDays(anchor, direction * 7));
  };

  const handleGridKeyDown = (event: KeyboardEvent<HTMLDivElement>) => {
    // Only day cells participate: chips handle their own Alt+Arrow shortcuts.
    const cell = (event.target as HTMLElement).closest<HTMLElement>("[data-day]");
    if (!cell || cell !== event.target) return;
    const key = cell.dataset.day ?? "";
    const index = days.findIndex((day) => dayKey(day) === key);
    if (index === -1) return;

    switch (event.key) {
      case "ArrowLeft": {
        const next = dayKey(days[Math.max(0, index - 1)]);
        setRovingKey(next);
        focusAfterRender(next);
        break;
      }
      case "ArrowRight": {
        const next = dayKey(days[Math.min(days.length - 1, index + 1)]);
        setRovingKey(next);
        focusAfterRender(next);
        break;
      }
      case "Home": {
        const next = dayKey(startOfWeek(days[index]));
        setRovingKey(next);
        focusAfterRender(next);
        break;
      }
      case "End": {
        const next = dayKey(addDays(startOfWeek(days[index]), 6));
        setRovingKey(next);
        focusAfterRender(next);
        break;
      }
      case "ArrowUp":
      case "ArrowDown": {
        const delta = event.key === "ArrowUp" ? -7 : 7;
        const targetIndex = index + delta;
        if (span === "week" || targetIndex < 0 || targetIndex >= days.length) {
          const target = addDays(days[index], delta);
          setRange(target);
          focusAfterRender(dayKey(target));
        } else {
          const next = dayKey(days[targetIndex]);
          setRovingKey(next);
          focusAfterRender(next);
        }
        break;
      }
      case "PageUp":
      case "PageDown": {
        const target = addMonths(days[index], event.key === "PageUp" ? -1 : 1);
        setRange(target);
        focusAfterRender(dayKey(target));
        break;
      }
      case "Enter":
      case " ": {
        setSelectedKey(key);
        break;
      }
      case "t":
      case "T": {
        goToday();
        break;
      }
      default:
        return;
    }
    event.preventDefault();
  };

  const handleDragStart = (event: DragEvent<HTMLButtonElement>, cardId: string) => {
    setDraggingId(cardId);
    event.dataTransfer.setData("text/plain", cardId);
    event.dataTransfer.effectAllowed = "move";
  };

  const handleDragEnd = () => {
    setDraggingId(null);
    setDragOverKey(null);
  };

  const handleDragOver = (event: DragEvent<HTMLDivElement>, key: string) => {
    if (!draggingId) return;
    event.preventDefault();
    event.dataTransfer.dropEffect = "move";
    if (dragOverKey !== key) setDragOverKey(key);
  };

  const handleDragLeave = (event: DragEvent<HTMLDivElement>, key: string) => {
    const related = event.relatedTarget as Node | null;
    if (related && event.currentTarget.contains(related)) return;
    setDragOverKey((current) => (current === key ? null : current));
  };

  const handleDrop = (event: DragEvent<HTMLDivElement>, day: Date) => {
    event.preventDefault();
    setDragOverKey(null);
    setDraggingId(null);
    const card = cardById.get(event.dataTransfer.getData("text/plain"));
    if (!card) return;
    const existing = parseDueDate(card.due_date);
    if (existing && isSameDay(existing, day)) return;
    onReschedule(card, combineDueDate(day, existing));
  };

  const chipProps = (card: Card, showMeta: boolean) => ({
    card,
    assigneeName: (card.assignee_ids ?? [])
      .map((id) => assigneeNames.get(id) ?? id)
      .join(", "),
    showMeta,
    dragging: draggingId === card.id,
    pending: pendingCardId === card.id,
    onOpen: onOpenTask,
    onReschedule,
    onDragStart: handleDragStart,
    onDragEnd: handleDragEnd,
  });

  const renderDay = (day: Date, weekLayout = false) => {
    const key = dayKey(day);
    const dayCards = byDay.get(key) ?? [];
    const outside = span === "month" && day.getMonth() !== anchor.getMonth();
    const isToday = isSameDay(day, today);
    const isSelected = selectedKey === key;
    const maxVisible = compact && !weekLayout ? 0 : weekLayout ? dayCards.length : 4;
    const visible = dayCards.slice(0, maxVisible);
    const hidden = dayCards.length - visible.length;

    return (
      <div
        key={key}
        ref={(element) => {
          if (element) dayRefs.current.set(key, element);
          else dayRefs.current.delete(key);
        }}
        role="gridcell"
        data-day={key}
        tabIndex={effectiveRoving === key ? 0 : -1}
        aria-label={`${formatDayLong(day)}${
          dayCards.length > 0
            ? `, ${formatNumber(dayCards.length)} task${dayCards.length === 1 ? "" : "s"}`
            : ", no tasks"
        }${outside ? ", outside the current month" : ""}`}
        aria-current={isToday ? "date" : undefined}
        aria-selected={compact && !weekLayout ? isSelected : undefined}
        onFocus={() => setRovingKey(key)}
        onClick={compact && !weekLayout ? () => setSelectedKey(key) : undefined}
        onDragOver={(event) => handleDragOver(event, key)}
        onDragLeave={(event) => handleDragLeave(event, key)}
        onDrop={(event) => handleDrop(event, day)}
        className={cn(
          "relative flex flex-col gap-1 border-b border-r border-slate-800 p-1 text-left transition-colors",
          "focus:outline-none focus-visible:z-10 focus-visible:ring-2 focus-visible:ring-inset focus-visible:ring-indigo-500",
          weekLayout ? "min-h-[96px] sm:min-h-[220px]" : "min-h-[64px] sm:min-h-[108px]",
          outside ? "bg-slate-950/50" : "bg-slate-900/20",
          isToday ? "bg-indigo-500/[0.06]" : null,
          isSelected ? "bg-indigo-500/10" : null,
          dragOverKey === key ? "bg-indigo-500/15 ring-2 ring-inset ring-indigo-500" : null,
        )}
      >
        <div className="flex items-center justify-between gap-1">
          <time
            dateTime={key}
            className={cn(
              "inline-flex h-5 min-w-5 items-center justify-center rounded-full px-1 text-[11px]",
              isToday
                ? "bg-indigo-600 font-semibold text-white"
                : outside
                  ? "text-slate-600"
                  : "text-slate-400",
            )}
          >
            {weekLayout ? `${formatDateWith(day, { weekday: "short" })} ` : ""}
            {formatNumber(day.getDate())}
          </time>
          {dayCards.length > 0 ? (
            <span className="text-[10px] text-slate-500">{formatNumber(dayCards.length)}</span>
          ) : null}
        </div>

        {compact && !weekLayout ? (
          <div className="flex flex-wrap items-center gap-0.5">
            {dayCards.slice(0, 3).map((card) => (
              <span
                key={card.id}
                role="img"
                title={`Priority: ${card.priority ?? "none"}`}
                aria-label={`Priority ${card.priority ?? "none"}`}
                className={cn("h-1.5 w-1.5", priorityDotClass(card.priority), priorityShapeClass(card.priority))}
              />
            ))}
            {dayCards.length > 3 ? (
              <span className="text-[9px] text-slate-500">+{formatNumber(dayCards.length - 3)}</span>
            ) : null}
          </div>
        ) : (
          <ul className="space-y-1">
            {visible.map((card) => (
              <li key={card.id}>
                <CalendarChip {...chipProps(card, weekLayout)} />
              </li>
            ))}
            {hidden > 0 ? (
              <li>
                <button
                  type="button"
                  onClick={(event) => {
                    event.stopPropagation();
                    setSelectedKey(key);
                  }}
                  className="w-full rounded px-1 py-0.5 text-left text-[10px] text-indigo-300 hover:bg-indigo-500/10 focus:outline-none focus-visible:ring-2 focus-visible:ring-indigo-500"
                >
                  +{formatNumber(hidden)} more
                </button>
              </li>
            ) : null}
            {weekLayout && dayCards.length === 0 ? (
              <li className="px-1 py-2 text-[11px] text-slate-600">No tasks</li>
            ) : null}
          </ul>
        )}
      </div>
    );
  };

  const selectedTasks = selectedKey ? (byDay.get(selectedKey) ?? []) : [];

  return (
    <div className="flex min-h-0 flex-1 flex-col" aria-busy={pendingCardId ? true : undefined}>
      <div className="flex flex-wrap items-center gap-2 border-b border-slate-800 px-4 py-2.5">
        <h2 className="text-sm font-semibold text-slate-100">{rangeTitle}</h2>
        <Badge variant="slate">
          {formatNumber(rangeCount)} in range{unscheduled.length > 0 ? ` · ${formatNumber(unscheduled.length)} unscheduled` : ""}
        </Badge>
        <div className="ml-auto flex flex-wrap items-center gap-1.5">
          <Button size="sm" variant="outline" onClick={() => step(-1)} aria-label={`Previous ${span}`}>
            <svg viewBox="0 0 20 20" fill="none" stroke="currentColor" strokeWidth="1.5" className="h-4 w-4" aria-hidden="true">
              <path d="M12 5l-5 5 5 5" strokeLinecap="round" strokeLinejoin="round" />
            </svg>
          </Button>
          <Button size="sm" variant="outline" onClick={goToday}>
            Today
          </Button>
          <Button size="sm" variant="outline" onClick={() => step(1)} aria-label={`Next ${span}`}>
            <svg viewBox="0 0 20 20" fill="none" stroke="currentColor" strokeWidth="1.5" className="h-4 w-4" aria-hidden="true">
              <path d="M8 5l5 5-5 5" strokeLinecap="round" strokeLinejoin="round" />
            </svg>
          </Button>
          <div
            role="group"
            aria-label="Calendar range"
            className="inline-flex items-center rounded-md border border-slate-800 bg-slate-900 p-0.5"
          >
            {(["month", "week"] as CalendarSpan[]).map((option) => (
              <button
                key={option}
                type="button"
                aria-pressed={span === option}
                onClick={() => setRange(anchor, option)}
                className={cn(
                  "h-7 rounded px-2 text-xs capitalize transition-colors focus:outline-none focus-visible:ring-2 focus-visible:ring-indigo-500",
                  span === option ? "bg-slate-800 text-indigo-300" : "text-slate-400 hover:text-slate-200",
                )}
              >
                {option}
              </button>
            ))}
          </div>
        </div>
      </div>

      <div className="min-h-0 flex-1 overflow-y-auto p-3 sm:p-4">
        {cards.length === 0 ? (
          <EmptyState
            title="No tasks to show"
            description={
              filtersActive
                ? "No task matches the current filters."
                : "This board has no tasks yet. Create one from the Board view."
            }
            action={
              filtersActive ? (
                <Button size="sm" variant="outline" onClick={onClearFilters}>
                  Clear filters
                </Button>
              ) : undefined
            }
          />
        ) : (
          <div className="mx-auto max-w-7xl space-y-3">
            {rangeCount === 0 ? (
              <p className="text-xs text-slate-500">
                No task has a due date in this range. Drag one from Unscheduled, or focus a task and press Alt+Right
                to schedule it.
              </p>
            ) : null}

            <div
              role="grid"
              aria-label={`Task calendar, ${rangeTitle}`}
              aria-readonly="true"
              onKeyDown={handleGridKeyDown}
              className="overflow-hidden rounded-lg border-l border-t border-slate-800"
            >
              <div
                role="row"
                className={cn(
                  "grid grid-cols-7 border-b border-slate-800 bg-slate-900/70",
                  span === "week" && "hidden sm:grid",
                )}
              >
                {weekdayLabels().map((label) => (
                  <div
                    key={label}
                    role="columnheader"
                    className="px-1.5 py-1 text-[10px] font-semibold uppercase tracking-wide text-slate-500"
                  >
                    {label}
                  </div>
                ))}
              </div>
              {span === "month" ? (
                chunk(days, 7).map((week) => (
                  <div role="row" key={dayKey(week[0])} className="grid grid-cols-7">
                    {week.map((day) => renderDay(day))}
                  </div>
                ))
              ) : (
                <div role="row" className="grid grid-cols-1 sm:grid-cols-7">
                  {days.map((day) => renderDay(day, true))}
                </div>
              )}
            </div>

            {selectedDate ? (
              <section
                aria-label={`Tasks on ${formatDayLong(selectedDate)}`}
                className="rounded-lg border border-slate-800 bg-slate-900/40 p-3"
              >
                <div className="mb-2 flex items-center justify-between gap-2">
                  <h2 className="text-xs font-semibold uppercase tracking-wide text-slate-400">
                    {formatDayLong(selectedDate)}
                  </h2>
                  <Button size="sm" variant="ghost" onClick={() => setSelectedKey(null)}>
                    Close
                  </Button>
                </div>
                {selectedTasks.length === 0 ? (
                  <p className="text-xs text-slate-500">
                    No tasks on this day. Drop a task here or press Alt+Right on an unscheduled one.
                  </p>
                ) : (
                  <ul className="space-y-1.5">
                    {selectedTasks.map((card) => (
                      <li key={card.id}>
                        <CalendarChip {...chipProps(card, true)} />
                      </li>
                    ))}
                  </ul>
                )}
              </section>
            ) : null}

            {unscheduled.length > 0 ? (
              <section
                aria-label="Unscheduled tasks"
                className="rounded-lg border border-slate-800 bg-slate-900/30 p-3"
              >
                <div className="mb-2 flex flex-wrap items-center gap-2">
                  <h2 className="text-xs font-semibold uppercase tracking-wide text-slate-400">Unscheduled</h2>
                  <Badge variant="slate">{formatNumber(unscheduled.length)}</Badge>
                  <span className="hidden text-[11px] text-slate-500 sm:inline">
                    Drag onto a day, or focus a task and press Alt+Right to schedule it for today.
                  </span>
                </div>
                <ul className="flex flex-wrap gap-1.5">
                  {unscheduled.map((card) => (
                    <li key={card.id} className="max-w-full sm:max-w-64">
                      <CalendarChip {...chipProps(card, false)} />
                    </li>
                  ))}
                </ul>
              </section>
            ) : null}

            <p id="calendar-help" className="text-[11px] text-slate-500">
              Arrow keys move between days, Home/End jump to the week edge, PageUp/PageDown change{" "}
              {span}, and Enter opens the agenda for a day. On a task chip, Alt+Arrow reschedules it by a
              day (up/down: a week) and Alt+Backspace clears its due date.
            </p>
          </div>
        )}
      </div>
    </div>
  );
}
