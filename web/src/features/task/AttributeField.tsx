import type { EntityAttribute } from "@/lib/api";
import { Input } from "@/components/ui/Input";
import { Select } from "@/components/ui/Select";
import { Textarea } from "@/components/ui/Textarea";
import { AssigneePicker } from "@/features/board/AssigneePicker";

const NUMERIC_TYPES = new Set(["number", "integer", "decimal", "currency", "rating"]);

const YES_NO = [{ value: "true", label: "Yes" }, { value: "false", label: "No" }];
const PEOPLE_TYPES = new Set(["user_reference", "agent_reference"]);
/** Types the server stores as a list. */
const LIST_TYPES = new Set(["multi_select", "entity_reference", ...PEOPLE_TYPES]);

export type FieldInput = string | string[];

export function initialInput(attr: EntityAttribute, stored: unknown): FieldInput {
  if (LIST_TYPES.has(attr.type)) return Array.isArray(stored) ? stored.map(String) : [];
  return stored === undefined || stored === null ? "" : String(stored);
}

export function fieldValue(attr: EntityAttribute, raw: FieldInput): unknown {
  if (Array.isArray(raw)) return raw.map((item) => item.trim()).filter(Boolean);
  if (NUMERIC_TYPES.has(attr.type)) {
    const n = Number(raw);
    return Number.isFinite(n) ? n : raw;
  }
  if (attr.type === "boolean") return raw === "true";
  return raw;
}

/** Input for an attribute the server stores as a list. */
function ListField({ attr, value, onChange }: { attr: EntityAttribute; value: string[]; onChange: (next: string[]) => void }) {
  const toggle = (item: string) =>
    onChange(value.includes(item) ? value.filter((other) => other !== item) : [...value, item]);
  if (PEOPLE_TYPES.has(attr.type)) {
    return (
      <>
        <span className="text-[11px] text-slate-500">{value.length} selected</span>
        <AssigneePicker open selectedIds={value} onToggle={toggle} />
      </>
    );
  }
  if (attr.type === "multi_select" && attr.options?.length) {
    return (
      <div className="flex flex-wrap gap-3">
        {attr.options.map((option) => (
          <label key={option.value} className="flex items-center gap-1.5 text-slate-300">
            <input type="checkbox" checked={value.includes(option.value)} onChange={() => toggle(option.value)} />
            {option.label || option.value}
          </label>
        ))}
      </div>
    );
  }
  return (
    <Input
      aria-label={attr.label || attr.key}
      value={value.join(",")}
      placeholder={attr.placeholder || "Separate values with commas"}
      onChange={(e) => onChange(e.target.value === "" ? [] : e.target.value.split(","))}
    />
  );
}

/** Nothing entered; a list of empty items counts as nothing too. */
export function isBlank(value: FieldInput): boolean {
  return !String(value).replace(/,/g, "").trim();
}

const LONG_TYPES = new Set(["text", "long_text", "rich_text"]);

/** The input for one attribute of a card type, with its label and error. */
export function AttributeField({
  attr,
  required,
  error,
  value,
  onChange,
}: {
  attr: EntityAttribute;
  required: boolean;
  error?: string;
  value: FieldInput;
  onChange: (next: FieldInput) => void;
}) {
  const options = attr.type === "boolean" ? YES_NO : attr.options ?? [];
  const isList = LIST_TYPES.has(attr.type);
  // A list has several controls, which one label cannot name.
  const Wrapper = isList ? "div" : "label";
  const invalid = error ? true : undefined;
  return (
    <Wrapper
      {...(isList ? { role: "group", "aria-label": attr.label || attr.key } : {})}
      className="block text-xs text-slate-400"
    >
      <span className="mb-1 flex items-center gap-1.5">
        <span className="font-medium text-slate-200">{attr.label || attr.key}</span>
        <span className="text-[10px] uppercase tracking-wide text-slate-500">{required ? "required" : "optional"}</span>
      </span>
      {isList ? (
        <ListField attr={attr} value={Array.isArray(value) ? value : []} onChange={onChange} />
      ) : options.length > 0 ? (
        <Select aria-invalid={invalid} value={String(value)} onChange={(e) => onChange(e.target.value)}>
          <option value="">Select…</option>
          {options.map((option) => (
            <option key={option.value} value={option.value}>{option.label || option.value}</option>
          ))}
        </Select>
      ) : LONG_TYPES.has(attr.type) ? (
        <Textarea aria-invalid={invalid} rows={3} value={String(value)} onChange={(e) => onChange(e.target.value)} />
      ) : (
        <Input
          aria-invalid={invalid}
          type={attr.type === "number" || attr.type === "integer" ? "number" : "text"}
          value={String(value)}
          placeholder={attr.placeholder}
          onChange={(e) => onChange(e.target.value)}
        />
      )}
      {attr.description ? <span className="mt-1 block text-[11px] text-slate-500">{attr.description}</span> : null}
      {error ? <span role="alert" className="mt-1 block text-[11px] text-red-400">{error}</span> : null}
    </Wrapper>
  );
}
