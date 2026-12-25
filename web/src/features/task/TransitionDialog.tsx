import { useEffect, useMemo, useState } from "react";
import { useQuery } from "@tanstack/react-query";
import { EntityAttribute, listTaskTypes, Task, WorkflowTransition } from "@/lib/api";
import { Button } from "@/components/ui/Button";
import { Dialog } from "@/components/ui/Dialog";
import { Input } from "@/components/ui/Input";
import { Select } from "@/components/ui/Select";
import { Textarea } from "@/components/ui/Textarea";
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

function fieldValue(attr: EntityAttribute, raw: string): unknown {
  if (NUMERIC_TYPES.has(attr.type)) {
    const n = Number(raw);
    return Number.isFinite(n) ? n : raw;
  }
  if (attr.type === "boolean") return raw === "true";
  return raw;
}

/**
 * Collects the attributes a workflow transition requires (or accepts), and the
 * resolution as well when the transition closes the card.
 */
export function TransitionDialog({ task, transition, pending, error, onClose, onSubmit }: TransitionDialogProps) {
  const [values, setValues] = useState<Record<string, string>>({});
  const [initialValues, setInitialValues] = useState<Record<string, string>>({});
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
    const initial: Record<string, string> = {};
    for (const attr of fields) {
      const current = task?.attributes?.[attr.key];
      initial[attr.key] = current === undefined || current === null ? "" : String(current);
    }
    setValues(initial);
    setInitialValues(initial);
    setErrors({});
    setClosing(initialClosing(transition));
  }, [transition?.key]); // eslint-disable-line react-hooks/exhaustive-deps

  if (!transition) return null;

  const submit = () => {
    const next: Record<string, string> = {};
    for (const attr of fields) {
      if (required.has(attr.key) && !(values[attr.key] ?? "").trim()) next[attr.key] = "Required for this transition";
    }
    setErrors(next);
    if (Object.keys(next).length > 0) return;
    // Send only what changed: the server keeps the other attributes, and
    // changing one the transition does not require needs edit permission.
    const attributes: Record<string, unknown> = {};
    for (const attr of fields) {
      const raw = values[attr.key] ?? "";
      if (raw !== "" && raw !== initialValues[attr.key]) attributes[attr.key] = fieldValue(attr, raw);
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
          return (
            <label key={attr.key} className="block text-xs text-slate-400">
              <span className="mb-1 flex items-center gap-1.5">
                <span className="font-medium text-slate-200">{attr.label || attr.key}</span>
                <span className="text-[10px] uppercase tracking-wide text-slate-500">
                  {isRequired ? "required" : "optional"}
                </span>
              </span>
              {attr.options && attr.options.length > 0 ? (
                <Select value={values[attr.key] ?? ""} onChange={(e) => setValues({ ...values, [attr.key]: e.target.value })}>
                  <option value="">Select…</option>
                  {attr.options.map((option) => <option key={option} value={option}>{option}</option>)}
                </Select>
              ) : attr.type === "text" ? (
                <Textarea rows={3} value={values[attr.key] ?? ""} onChange={(e) => setValues({ ...values, [attr.key]: e.target.value })} />
              ) : (
                <Input
                  type={attr.type === "number" || attr.type === "integer" ? "number" : "text"}
                  value={values[attr.key] ?? ""}
                  placeholder={attr.placeholder}
                  onChange={(e) => setValues({ ...values, [attr.key]: e.target.value })}
                />
              )}
              {attr.description ? <span className="mt-1 block text-[11px] text-slate-500">{attr.description}</span> : null}
              {err ? <span role="alert" className="mt-1 block text-[11px] text-red-400">{err}</span> : null}
            </label>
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
