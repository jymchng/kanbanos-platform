import { useRef } from "react";
import { useNames, type LookupKind } from "./lookup";
import { NamePicker } from "./NamePicker";

/**
 * A field that stores ids, separated by commas, and shows and picks names.
 * With `single` it holds at most one.
 */
export function NamedIdsField(props: {
  kind: LookupKind;
  label: string;
  ariaLabel?: string;
  value: string;
  onChange: (value: string) => void;
  single?: boolean;
  readOnly?: boolean;
}) {
  const { kind, value, onChange, single, readOnly } = props;
  const input = useRef<HTMLInputElement>(null);
  const list = useRef<HTMLDivElement>(null);
  const ids = value.split(",").map((id) => id.trim()).filter(Boolean);
  const names = useNames(kind, ids);
  const what = props.ariaLabel ?? props.label;

  const remove = (id: string) => {
    onChange(ids.filter((other) => other !== id).join(","));
    // The button goes away with its name.
    window.setTimeout(() => (input.current ?? list.current)?.focus(), 0);
  };

  const chosen = ids.length > 0 ? (
    <ul aria-label={`Chosen: ${what}`} className="mb-1 flex flex-wrap gap-1">
      {ids.map((id) => {
        const name = names.get(id)?.name ?? id;
        return (
          <li key={id} title={id} className="flex max-w-full items-center gap-1 rounded border border-slate-700 px-1.5 text-xs text-slate-200">
            <span className="min-w-0 break-all">{name}</span>
            {readOnly ? null : (
              <button type="button" aria-label={`Remove ${name}`} className="min-h-6 min-w-6 text-slate-400 hover:text-slate-100" onClick={() => remove(id)}>
                ×
              </button>
            )}
          </li>
        );
      })}
    </ul>
  ) : null;

  return (
    <div ref={list} tabIndex={-1} className="min-w-0 text-sm normal-case tracking-normal">
      {readOnly || (single && ids.length > 0) ? (
        <>
          <p className="mb-1 text-slate-300">{props.label}</p>
          {chosen ?? <p className="text-xs text-slate-400">None</p>}
        </>
      ) : (
        <>
          <NamePicker
            ref={input}
            kind={kind}
            label={props.label}
            ariaLabel={props.ariaLabel}
            value={null}
            onChange={(item) => {
              if (item && !ids.includes(item.id)) onChange([...ids, item.id].join(","));
              if (single) window.setTimeout(() => list.current?.focus(), 0);
            }}
          />
          {chosen}
        </>
      )}
    </div>
  );
}
