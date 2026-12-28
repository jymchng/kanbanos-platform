import { forwardRef, useEffect, useId, useState } from "react";
import type { KeyboardEvent } from "react";
import { Input } from "@/components/ui/Input";
import { cn } from "@/components/ui/cn";
import { useDebouncedValue } from "@/lib/useDebouncedValue";
import { isId, KIND_WORDS, pathText, useLookup, type LookupKind, type Named } from "./lookup";

export interface NamePickerProps {
  kind: LookupKind;
  label: string;
  /** Read instead of `label` where several fields share one. */
  ariaLabel?: string;
  value: Named | null;
  onChange: (value: Named | null) => void;
  error?: string | null;
}

/** Finds a workspace, node, board or person by name, or by a pasted id. */
export const NamePicker = forwardRef<HTMLInputElement, NamePickerProps>(function NamePicker(
  { kind, label, ariaLabel, value, onChange, error },
  ref,
) {
  const base = useId();
  const [term, setTerm] = useState("");
  const [open, setOpen] = useState(false);
  const [active, setActive] = useState(0);
  const typed = term.trim();
  const settled = useDebouncedValue(typed, 250);
  const { items, more, pending, failed, retry } = useLookup(kind, settled, open);
  const words = KIND_WORDS[kind];
  const waiting = pending || settled !== typed;
  const current = waiting || failed ? undefined : items[Math.min(active, items.length - 1)];

  useEffect(() => setActive(0), [settled, kind]);
  useEffect(() => {
    if (current && open) document.getElementById(`${base}-${current.id}`)?.scrollIntoView?.({ block: "nearest" });
  }, [base, current, open]);

  const choose = (item: Named) => {
    onChange(item);
    setTerm("");
    setOpen(false);
  };

  const onKeyDown = (event: KeyboardEvent) => {
    if (event.key === "ArrowDown" || event.key === "ArrowUp") {
      event.preventDefault();
      if (!open) setOpen(true);
      else if (items.length > 0) {
        setActive((Math.min(active, items.length - 1) + (event.key === "ArrowDown" ? 1 : -1) + items.length) % items.length);
      }
    } else if (event.key === "Enter" && open) {
      event.preventDefault();
      if (current) choose(current);
    } else if (event.key === "Escape" && open) {
      // Only the list closes, not a dialog around it.
      event.stopPropagation();
      setOpen(false);
    }
  };

  return (
    <div className="min-w-0 text-sm">
      <label htmlFor={base} className="mb-1 block text-slate-300">{label}</label>
      <Input
        ref={ref}
        id={base}
        role="combobox"
        aria-label={ariaLabel}
        aria-expanded={open}
        aria-controls={`${base}-list`}
        aria-autocomplete="list"
        aria-activedescendant={open && current ? `${base}-${current.id}` : undefined}
        aria-invalid={error ? true : undefined}
        aria-describedby={`${base}-hint`}
        autoComplete="off"
        placeholder={`Search ${words.many} or paste an id`}
        value={value ? value.name : term}
        onChange={(event) => {
          if (value) onChange(null);
          setTerm(event.target.value);
          setOpen(true);
        }}
        onClick={() => setOpen(true)}
        onKeyDown={onKeyDown}
        onBlur={() => setOpen(false)}
      />
      <p id={`${base}-hint`} className={cn("mt-1 break-words text-xs", error ? "text-red-300" : "text-slate-400")}>
        {error ?? (value ? [pathText(value.path), value.archived ? "archived" : ""].filter(Boolean).join(" · ") : "")}
      </p>
      {open ? (
        // Pressing the mouse here must not take focus from the input, which closes the list.
        <div className="mt-1 rounded border border-slate-700 bg-slate-900 p-1" onMouseDown={(event) => event.preventDefault()}>
          <ul id={`${base}-list`} role="listbox" aria-label={label} className="max-h-56 overflow-y-auto">
            {waiting || failed
              ? null
              : items.map((item) => (
                  <li
                    key={item.id}
                    id={`${base}-${item.id}`}
                    role="option"
                    aria-selected={item === current}
                    onClick={() => choose(item)}
                    className={cn(
                      "cursor-pointer break-words rounded px-2 py-1.5",
                      item === current ? "bg-indigo-600/20 text-indigo-100" : "text-slate-300 hover:bg-slate-800/70",
                    )}
                  >
                    {item.name}
                    {item.archived ? " (archived)" : ""}
                    {item.path.length > 0 ? <span className="block text-xs text-slate-400">{pathText(item.path)}</span> : null}
                  </li>
                ))}
          </ul>
          <div role="status" className="px-2 text-xs text-slate-400">
            {failed ? (
              <span className="text-red-300">
                Could not search {words.many}.{" "}
                <button type="button" className="underline" onClick={retry}>Retry</button>
              </span>
            ) : waiting ? (
              "Searching…"
            ) : items.length === 0 ? (
              isId(settled) ? `No ${words.one} has this id.` : settled ? `No ${words.one} matches "${settled}".` : `There are no ${words.many} yet.`
            ) : more ? (
              "There are more. Type more of the name."
            ) : null}
          </div>
        </div>
      ) : null}
    </div>
  );
});
