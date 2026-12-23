import { useRef } from "react";
import type { KeyboardEvent } from "react";
import { cn } from "./cn";

export interface TabItem {
  key: string;
  label: string;
}

export interface TabsProps {
  items: TabItem[];
  value: string;
  onChange: (key: string) => void;
  className?: string;
}

/**
 * Accessible tab strip with roving tabindex. Arrow keys (and Up/Down) move
 * between tabs, Home/End jump to the ends, and moving focus also activates the
 * tab. Enter/Space keep their native button behavior.
 */
export function Tabs({ items, value, onChange, className }: TabsProps) {
  const refs = useRef(new Map<string, HTMLButtonElement>());

  const activate = (index: number) => {
    if (items.length === 0) return;
    const next = items[(index + items.length) % items.length];
    onChange(next.key);
    refs.current.get(next.key)?.focus();
  };

  const onKeyDown = (event: KeyboardEvent<HTMLDivElement>) => {
    const current = items.findIndex((item) => item.key === value);
    switch (event.key) {
      case "ArrowRight":
      case "ArrowDown":
        event.preventDefault();
        activate(current + 1);
        break;
      case "ArrowLeft":
      case "ArrowUp":
        event.preventDefault();
        activate(current - 1);
        break;
      case "Home":
        event.preventDefault();
        activate(0);
        break;
      case "End":
        event.preventDefault();
        activate(items.length - 1);
        break;
      default:
        break;
    }
  };

  return (
    <div
      className={cn("flex gap-1 overflow-x-auto border-b border-slate-800", className)}
      role="tablist"
      aria-orientation="horizontal"
      onKeyDown={onKeyDown}
    >
      {items.map((item) => {
        const active = item.key === value;
        return (
          <button
            key={item.key}
            ref={(node) => {
              if (node) refs.current.set(item.key, node);
              else refs.current.delete(item.key);
            }}
            type="button"
            role="tab"
            aria-selected={active}
            tabIndex={active ? 0 : -1}
            onClick={() => onChange(item.key)}
            className={cn(
              "-mb-px whitespace-nowrap rounded-t border border-transparent px-3 py-2 font-mono text-[10px] font-bold uppercase tracking-label transition-colors",
              active
                ? "border-slate-800 border-b-slate-900 bg-slate-900 text-indigo-600 dark:text-indigo-300"
                : "text-slate-500 hover:bg-slate-900/60 hover:text-slate-200",
            )}
          >
            {item.label}
          </button>
        );
      })}
    </div>
  );
}
