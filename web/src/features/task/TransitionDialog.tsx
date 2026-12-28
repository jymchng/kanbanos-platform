import { useEffect, useMemo, useState } from "react";
import { useQuery } from "@tanstack/react-query";
import { EntityAttribute, listTaskTypes, Task, WorkflowTransition } from "@/lib/api";
import { Button } from "@/components/ui/Button";
import { Dialog } from "@/components/ui/Dialog";
import { AttributeField, fieldValue, initialInput, isBlank, type FieldInput } from "./AttributeField";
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
      if (required.has(attr.key) && isBlank(edits[attr.key] ?? storedInput(attr))) next[attr.key] = "Required for this transition";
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
        {fields.map((attr) => (
          <AttributeField
            key={attr.key}
            attr={attr}
            required={required.has(attr.key)}
            error={errors[attr.key]}
            value={edits[attr.key] ?? storedInput(attr)}
            onChange={(next) => setEdits({ ...edits, [attr.key]: next })}
          />
        ))}
        {transition.to_terminal && task ? (
          <div className="space-y-2">
            <p className="text-xs font-medium text-slate-200">Resolution</p>
            <ResolutionFields task={task} transition={transition} value={closing} onChange={setClosing} />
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
