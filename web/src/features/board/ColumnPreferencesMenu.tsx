// Toolbar popover for showing/hiding and reordering board columns. The
// preferences are owned by useColumnPreferences (per board and identity).

import { KeyboardEvent as ReactKeyboardEvent, useEffect, useRef, useState } from "react";
import { Badge } from "@/components/ui/Badge";
import { Button } from "@/components/ui/Button";
import { cn } from "@/components/ui/cn";
import { formatNumber } from "@/lib/format";
import type { ColumnPreferencesController } from "./useColumnPreferences";

export interface ColumnOption {
  key: string;
  label: string;
}

export interface ColumnPreferencesMenuProps {
  columns: ColumnOption[];
  controller: ColumnPreferencesController;
  /** Saved view being edited, if any; its name scopes the popover. */
  activeViewName?: string | null;
}

function ArrowIcon({ direction }: { direction: "up" | "down" }) {
  return (
    <svg viewBox="0 0 20 20" fill="none" stroke="currentColor" strokeWidth={1.6} className="h-3.5 w-3.5" aria-hidden="true">
      <path d={direction === "up" ? "M6 12l4-4 4 4" : "M6 8l4 4 4-4"} strokeLinecap="round" strokeLinejoin="round" />
    </svg>
  );
}

export function ColumnPreferencesMenu({ columns, controller, activeViewName }: ColumnPreferencesMenuProps) {
  const [open, setOpen] = useState(false);
  const containerRef = useRef<HTMLDivElement>(null);
  const triggerRef = useRef<HTMLButtonElement>(null);
  const { preferences } = controller;
  const byKey = new Map(columns.map((column) => [column.key, column]));
  const ordered = preferences.order.map((key) => byKey.get(key)).filter((column): column is ColumnOption => !!column);
  const hidden = preferences.hidden.length;

  useEffect(() => {
    if (!open) return;
    const onPointerDown = (event: MouseEvent | TouchEvent) => {
      if (containerRef.current?.contains(event.target as Node)) return;
      setOpen(false);
    };
    document.addEventListener("mousedown", onPointerDown);
    document.addEventListener("touchstart", onPointerDown);
    return () => {
      document.removeEventListener("mousedown", onPointerDown);
      document.removeEventListener("touchstart", onPointerDown);
    };
  }, [open]);

  // Escape closes the popover from anywhere, not only while focus is inside
  // the panel (the panel is not a focus trap).
  useEffect(() => {
    if (!open) return;
    const onKey = (event: KeyboardEvent) => {
      if (event.key !== "Escape") return;
      setOpen(false);
      triggerRef.current?.focus();
    };
    document.addEventListener("keydown", onKey);
    return () => document.removeEventListener("keydown", onKey);
  }, [open]);

  const onKeyDown = (event: ReactKeyboardEvent<HTMLDivElement>) => {
    if (event.key !== "Escape") return;
    event.stopPropagation();
    setOpen(false);
    triggerRef.current?.focus();
  };

  return (
    <div ref={containerRef} className="relative">
      <Button
        ref={triggerRef}
        variant={open ? "secondary" : "outline"}
        onClick={() => setOpen((value) => !value)}
        aria-expanded={open}
        aria-haspopup="dialog"
        aria-controls="column-preferences-panel"
        disabled={columns.length === 0}
      >
        Columns
        {hidden > 0 ? (
          <span className="rounded-full bg-slate-700 px-1.5 text-[10px] text-slate-200">{formatNumber(hidden)} hidden</span>
        ) : null}
      </Button>

      {open ? (
        <div
          id="column-preferences-panel"
          role="dialog"
          aria-label="Column preferences"
          onKeyDown={onKeyDown}
          className="fixed inset-x-3 bottom-3 z-40 max-h-[80vh] overflow-y-auto rounded-lg border border-slate-800 bg-slate-900 p-2 shadow-2xl sm:absolute sm:inset-x-auto sm:bottom-auto sm:end-0 sm:mt-1 sm:w-72"
        >
          <div className="flex items-center justify-between gap-2 px-2 pb-2 pt-1">
            <p className="min-w-0 truncate text-[11px] font-semibold uppercase tracking-wide text-slate-400">
              Columns · {activeViewName ?? "Board"}
            </p>
            <Badge variant={activeViewName ? "indigo" : "slate"}>
              {activeViewName ? "View" : "Default"} · {formatNumber(ordered.length - hidden)} shown
            </Badge>
          </div>
          <ul className="max-h-[45vh] space-y-0.5 overflow-y-auto">
            {ordered.map((column, index) => {
              const visible = !preferences.hidden.includes(column.key);
              return (
                <li key={column.key} className="flex items-center gap-1 rounded px-1 py-1 hover:bg-slate-800/60">
                  <label className="flex min-w-0 flex-1 items-center gap-2 text-xs text-slate-200">
                    <input
                      type="checkbox"
                      checked={visible}
                      onChange={() => controller.toggle(column.key)}
                      aria-label={`Show ${column.label}`}
                    />
                    <span className={cn("truncate", !visible && "text-slate-500 line-through")}>{column.label}</span>
                  </label>
                  <button
                    type="button"
                    aria-label={`Move ${column.label} up`}
                    title={`Move ${column.label} up`}
                    disabled={index === 0}
                    onClick={() => controller.move(column.key, -1)}
                    className="rounded p-1 text-slate-400 hover:bg-slate-700 hover:text-slate-100 disabled:cursor-not-allowed disabled:opacity-30"
                  >
                    <ArrowIcon direction="up" />
                  </button>
                  <button
                    type="button"
                    aria-label={`Move ${column.label} down`}
                    title={`Move ${column.label} down`}
                    disabled={index === ordered.length - 1}
                    onClick={() => controller.move(column.key, 1)}
                    className="rounded p-1 text-slate-400 hover:bg-slate-700 hover:text-slate-100 disabled:cursor-not-allowed disabled:opacity-30"
                  >
                    <ArrowIcon direction="down" />
                  </button>
                </li>
              );
            })}
          </ul>
          <div className="mt-2 border-t border-slate-800 pt-2">
            <Button size="sm" variant="ghost" className="w-full" onClick={controller.reset}>
              Reset to board default
            </Button>
            {activeViewName ? (
              <p className="px-2 pt-1 text-center text-[10px] text-slate-500">
                Removes this view’s column override; the board defaults return.
              </p>
            ) : null}
          </div>
        </div>
      ) : null}
    </div>
  );
}
