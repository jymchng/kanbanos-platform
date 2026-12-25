import { useEffect, useMemo, useState } from "react";
import { useQuery } from "@tanstack/react-query";
import { EntityAttribute, listTaskTypes, Task, WorkflowTransition } from "@/lib/api";
import { Button } from "@/components/ui/Button";
import { Dialog } from "@/components/ui/Dialog";
import { Input } from "@/components/ui/Input";
import { Select } from "@/components/ui/Select";
import { Textarea } from "@/components/ui/Textarea";
import { AssigneePicker } from "@/features/board/AssigneePicker";
import { Closing, closingComplete, initialClosing, ResolutionFields } from "./ResolutionFields";

export interface TransitionDialogProps {
  task: Task | null;
  transition: WorkflowTransition | null;
  pending: boolean;
  error?: string | null;
  onClose: () => void;
  /** `closing` is set only when the transition ends in a terminal state. */
  onSubmit: (attributes: Record<string, unknown>, closing?: Closing) => void;
}

const NUMERIC_TYPES = new Set(["number", "integer", "decimal", "currency", "rating"]);

const YES_NO = [{ value: "true", label: "Yes" }, { value: "false", label: "No" }];
const PEOPLE_TYPES = new Set(["user_reference", "agent_reference"]);
/** Types the server stores as a list. */
const LIST_TYPES = new Set(["multi_select", "entity_reference", ...PEOPLE_TYPES]);

type FieldInput = string | string[];

function initialInput(attr: EntityAttribute, stored: unknown): FieldInput {
  if (LIST_TYPES.has(attr.type)) return Array.isArray(stored) ? stored.map(String) : [];
  return stored === undefined || stored === null ? "" : String(stored);
}

function fieldValue(attr: EntityAttribute, raw: FieldInput): unknown {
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

/**
 * Collects the attributes a workflow transition requires (or accepts), and the
 * resolution as well when the transition closes the card.
 */
export function TransitionDialog({ task, transition, pending, error, onClose, onSubmit }: TransitionDialogProps) {
  // Only what the user entered. Everything else shows the stored value, also
  // when the task types arrive after the dialog opened.
  const [edits, setEdits] = useState<Record<string, FieldInput>>({});
  const [errors, setErrors] = useState<Record<string, string>>({});
  const [closing, setClosing] = useState<Closing>({ resolution: "", duplicateOf: "" });
  const types = useQuery({ queryKey: ["task-types"], queryFn: () => listTaskTypes(), enabled: transition !== null });

  const required = useMemo(() => new Set(transition?.required_fields ?? []), [transition]);
  const fields = useMemo(() => {
    const schema = types.data?.find((t) => t.key === task?.type_key)?.attribute_schema ?? [];
    const out = [...schema];
    for (const key of required) {
      if (!out.some((a) => a.key === key)) out.push({ key, label: key, type: "string" });
    }
    return out;
  }, [types.data, task?.type_key, required]);

  useEffect(() => {
    if (!transition) return;
    setEdits({});
    setErrors({});
    setClosing(initialClosing(transition));
  }, [transition?.key]); // eslint-disable-line react-hooks/exhaustive-deps

  if (!transition) return null;

  const storedInput = (attr: EntityAttribute) => initialInput(attr, task?.attributes?.[attr.key]);

  const submit = () => {
    const next: Record<string, string> = {};
    for (const attr of fields) {
      if (required.has(attr.key) && !String(edits[attr.key] ?? storedInput(attr)).replace(/,/g, "").trim()) next[attr.key] = "Required for this transition";
    }
    setErrors(next);
    if (Object.keys(next).length > 0) return;
    // Send only what changed: the server keeps the other attributes, and
    // changing one the transition does not require needs edit permission.
    const attributes: Record<string, unknown> = {};
    for (const attr of fields) {
      const raw = edits[attr.key];
      if (raw === undefined || raw === "" || JSON.stringify(raw) === JSON.stringify(storedInput(attr))) continue;
      attributes[attr.key] = fieldValue(attr, raw);
    }
    if (transition.to_terminal) onSubmit(attributes, closing);
    else onSubmit(attributes);
  };

  return (
    <Dialog open onClose={onClose} title={transition.label || transition.key} widthClassName="max-w-lg">
      <p className="mb-3 text-xs text-slate-500">{transition.description || `Move to ${transition.to}.`}</p>
      <div className="space-y-3">
        {fields.map((attr) => {
          const isRequired = required.has(attr.key);
          const err = errors[attr.key];
          const value = edits[attr.key] ?? storedInput(attr);
          const set = (next: FieldInput) => setEdits({ ...edits, [attr.key]: next });
          // A list has several controls, which one label cannot name.
          const options = attr.type === "boolean" ? YES_NO : attr.options ?? [];
          const isList = LIST_TYPES.has(attr.type);
          const Wrapper = isList ? "div" : "label";
          return (
            <Wrapper
              key={attr.key}
              {...(isList ? { role: "group", "aria-label": attr.label || attr.key } : {})}
              className="block text-xs text-slate-400"
            >
              <span className="mb-1 flex items-center gap-1.5">
                <span className="font-medium text-slate-200">{attr.label || attr.key}</span>
                <span className="text-[10px] uppercase tracking-wide text-slate-500">
                  {isRequired ? "required" : "optional"}
                </span>
              </span>
              {isList ? (
                <ListField attr={attr} value={Array.isArray(value) ? value : []} onChange={set} />
              ) : options.length > 0 ? (
                <Select value={String(value)} onChange={(e) => set(e.target.value)}>
                  <option value="">Select…</option>
                  {options.map((option) => (
                    <option key={option.value} value={option.value}>{option.label || option.value}</option>
                  ))}
                </Select>
              ) : attr.type === "text" ? (
                <Textarea rows={3} value={String(value)} onChange={(e) => set(e.target.value)} />
              ) : (
                <Input
                  type={attr.type === "number" || attr.type === "integer" ? "number" : "text"}
                  value={String(value)}
                  placeholder={attr.placeholder}
                  onChange={(e) => set(e.target.value)}
                />
              )}
              {attr.description ? <span className="mt-1 block text-[11px] text-slate-500">{attr.description}</span> : null}
              {err ? <span role="alert" className="mt-1 block text-[11px] text-red-400">{err}</span> : null}
            </Wrapper>
          );
        })}
        {transition.to_terminal ? (
          <div className="space-y-2">
            <p className="text-xs font-medium text-slate-200">Resolution</p>
            <ResolutionFields transition={transition} value={closing} onChange={setClosing} />
          </div>
        ) : null}
      </div>
      {error ? <p role="alert" className="mt-3 text-xs text-red-400">{error}</p> : null}
      <div className="mt-4 flex justify-end gap-2">
        <Button size="sm" variant="ghost" onClick={onClose} disabled={pending}>Cancel</Button>
        <Button
          size="sm"
          variant="primary"
          onClick={submit}
          disabled={pending || (transition.to_terminal && !closingComplete(transition, closing))}
        >
          {pending ? "Moving…" : "Confirm move"}
        </Button>
      </div>
    </Dialog>
  );
}
