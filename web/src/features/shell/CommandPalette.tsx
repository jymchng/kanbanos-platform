import { useEffect, useId, useMemo, useRef, useState } from "react";
import type { KeyboardEvent as ReactKeyboardEvent } from "react";
import { Dialog } from "@/components/ui/Dialog";
import { Input } from "@/components/ui/Input";
import { cn } from "@/components/ui/cn";
import { useListPrefetch } from "@/lib/useListPrefetch";
import { formatNumber } from "@/lib/format";
import { addFound, CommandItem, groupCommands } from "./commandPalette";

export interface CommandPaletteProps {
  open: boolean;
  onClose: () => void;
  items: CommandItem[];
  placeholder?: string;
  onQueryChange?: (query: string) => void;
  /** Items found elsewhere for the current query; shown as they are, unfiltered. */
  search?: { items: CommandItem[]; pending: boolean; failed: boolean; retry: () => void };
}

/**
 * Cmd/Ctrl+K palette with fuzzy search, grouped results and full keyboard
 * navigation. The surrounding Dialog owns focus entry and restoration.
 */
export function CommandPalette({
  open,
  onClose,
  items,
  placeholder = "Search boards, tasks and actions...",
  onQueryChange,
  search,
}: CommandPaletteProps) {
  const baseId = useId();
  const listId = `${baseId}-list`;
  const [query, setQuery] = useState("");
  const [activeIndex, setActiveIndex] = useState(0);
  const listRef = useRef<HTMLDivElement>(null);

  const found = search?.items;
  const groups = useMemo(() => addFound(groupCommands(items, query), found, query), [items, query, found]);
  const visible = useMemo(() => groups.flatMap((group) => group.items), [groups]);
  const indexById = useMemo(() => new Map(visible.map((item, index) => [item.id, index])), [visible]);
  const activeItem = visible[activeIndex];
  const prefetchers = useMemo(
    () => new Map(items.filter((item) => item.prefetch).map((item) => [item.id, item.prefetch!])),
    [items],
  );
  const listIntent = useListPrefetch((id) => prefetchers.get(id)?.());

  // Every open starts from a clean query and selection.
  useEffect(() => {
    if (!open) return;
    setQuery("");
    onQueryChange?.("");
    setActiveIndex(0);
  }, [open]); // eslint-disable-line react-hooks/exhaustive-deps

  useEffect(() => {
    setActiveIndex(0);
  }, [query]);

  // Results that arrive later must not move the user's selection to another
  // item. The first item stays the default until the user moves.
  const selectedId = useRef<string | undefined>(undefined);
  useEffect(() => {
    if (activeIndex === 0) return;
    const kept = visible.findIndex((item) => item.id === selectedId.current);
    setActiveIndex(kept >= 0 ? kept : Math.max(0, Math.min(activeIndex, visible.length - 1)));
  }, [visible]); // eslint-disable-line react-hooks/exhaustive-deps
  useEffect(() => {
    selectedId.current = visible[activeIndex]?.id;
  }, [visible, activeIndex]);

  // Keep the keyboard selection inside the scroll viewport.
  useEffect(() => {
    if (!open) return;
    const node = listRef.current?.querySelector<HTMLElement>(`[data-command-index="${activeIndex}"]`);
    node?.scrollIntoView?.({ block: "nearest" });
  }, [activeIndex, open]);

  const nothing = search ? "Nothing found" : "No matching commands";

  const choose = (item: CommandItem) => {
    onClose();
    item.run();
  };

  const handleKeyDown = (event: ReactKeyboardEvent<HTMLInputElement>) => {
    if (event.key === "ArrowDown") {
      event.preventDefault();
      setActiveIndex((index) => (visible.length === 0 ? 0 : (index + 1) % visible.length));
    } else if (event.key === "ArrowUp") {
      event.preventDefault();
      setActiveIndex((index) => (visible.length === 0 ? 0 : (index - 1 + visible.length) % visible.length));
    } else if (event.key === "PageDown") {
      event.preventDefault();
      setActiveIndex((index) => Math.min(index + 5, Math.max(visible.length - 1, 0)));
    } else if (event.key === "PageUp") {
      event.preventDefault();
      setActiveIndex((index) => Math.max(index - 5, 0));
    } else if (event.key === "Home") {
      event.preventDefault();
      setActiveIndex(0);
    } else if (event.key === "End") {
      event.preventDefault();
      setActiveIndex(Math.max(visible.length - 1, 0));
    } else if (event.key === "Enter") {
      event.preventDefault();
      if (activeItem) choose(activeItem);
    } else if (event.key === "Escape") {
      event.preventDefault();
      onClose();
    }
  };

  return (
    <Dialog open={open} onClose={onClose} title="Command palette" widthClassName="max-w-xl">
      <div className="space-y-3">
        <Input
          data-autofocus
          role="combobox"
          aria-label="Command search"
          aria-haspopup="listbox"
          aria-expanded={open}
          aria-controls={listId}
          aria-activedescendant={activeItem ? `${listId}-option-${indexById.get(activeItem.id)}` : undefined}
          aria-autocomplete="list"
          placeholder={placeholder}
          value={query}
          onChange={(event) => {
            setQuery(event.target.value);
            onQueryChange?.(event.target.value);
          }}
          onKeyDown={handleKeyDown}
        />

        {query.trim() ? (
          <p role="status" aria-live="polite" className="sr-only">
            {search?.pending
              ? "Searching"
              : visible.length === 0
                ? nothing
                : `${formatNumber(visible.length)} ${search ? "result" : "command"}${visible.length === 1 ? "" : "s"}`}
          </p>
        ) : null}

        {groups.length === 0 && !search?.pending && !search?.failed ? (
          <p className="px-2 py-6 text-center text-xs text-slate-500">{nothing}.</p>
        ) : null}

        <div
          ref={listRef}
          id={listId}
          role="listbox"
          aria-label="Commands"
          {...listIntent}
          className="max-h-[50vh] overflow-y-auto"
        >
          {groups.map((group, groupIndex) => (
              <div
                key={group.name}
                role="group"
                aria-labelledby={`${baseId}-group-${groupIndex}`}
                className="pb-1"
              >
                <p
                  id={`${baseId}-group-${groupIndex}`}
                  className="px-2 pb-1 pt-2 font-mono text-[10px] uppercase tracking-label text-slate-500"
                >
                  {group.name}
                </p>
                {group.items.map((item) => {
                  const index = indexById.get(item.id) ?? 0;
                  const selected = index === activeIndex;
                  return (
                    <div
                      key={item.id}
                      id={`${listId}-option-${index}`}
                      role="option"
                      aria-selected={selected}
                      data-command-index={index}
                      data-prefetch-id={item.prefetch ? item.id : undefined}
                      onMouseMove={() => setActiveIndex(index)}
                      onClick={() => choose(item)}
                      className={cn(
                        "flex cursor-pointer items-center gap-2 rounded px-2 py-1.5 text-[13px] transition-colors",
                        selected
                          ? "bg-indigo-600/20 text-indigo-100"
                          : "text-slate-300 hover:bg-slate-800/70",
                      )}
                    >
                      <span className="min-w-0 flex-1 truncate">{item.label}</span>
                      {item.hint ? (
                        <span className="shrink-0 font-mono text-[10px] uppercase tracking-label text-slate-500">
                          {item.hint}
                        </span>
                      ) : null}
                      {item.shortcut ? (
                        <kbd className="shrink-0 rounded border border-slate-700 px-1 font-mono text-[10px] text-slate-400">
                          {item.shortcut}
                        </kbd>
                      ) : null}
                    </div>
                  );
                })}
              </div>
            ))}
        </div>

        {search?.pending ? <p className="px-2 text-xs text-slate-500">Searching…</p> : null}
        {search?.failed ? (
          <p role="alert" className="px-2 text-xs text-red-400">
            The search failed.{" "}
            <button type="button" className="underline underline-offset-2 hover:text-red-300" onClick={search.retry}>
              Retry
            </button>
          </p>
        ) : null}

        <p className="border-t border-slate-800 pt-2 font-mono text-[10px] uppercase tracking-label text-slate-600">
          ↑↓ navigate · Enter select · Esc close
        </p>
      </div>
    </Dialog>
  );
}

// Kept here for existing importers; the shell imports the tiny module directly
// so it can lazy-load this palette.
export { isCommandPaletteShortcut, useCommandPaletteHotkey } from "./useCommandPaletteHotkey";
