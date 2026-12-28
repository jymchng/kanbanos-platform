import type { Task, WorkflowTransition } from "@/lib/api";
import { Select } from "@/components/ui/Select";
import { CardPicker } from "./CardPicker";

/** How a closing transition ends the card. */
export interface Closing {
  resolution: string;
  duplicateOf: string;
}

/** Leaves the choice open only when the workflow insists on a resolution. */
export function initialClosing(transition: WorkflowTransition): Closing {
  return { resolution: transition.require_resolution ? "" : "completed", duplicateOf: "" };
}

export function needsDuplicateOf(transition: WorkflowTransition, closing: Closing): boolean {
  return closing.resolution === "duplicate" || Boolean(transition.require_duplicate_of);
}

export function closingComplete(transition: WorkflowTransition, closing: Closing): boolean {
  if (transition.require_resolution && !closing.resolution) return false;
  return !needsDuplicateOf(transition, closing) || closing.duplicateOf.trim() !== "";
}

export interface ResolutionFieldsProps {
  task: Pick<Task, "id" | "workspace_id">;
  transition: WorkflowTransition;
  value: Closing;
  onChange: (value: Closing) => void;
}

export function ResolutionFields({ task, transition, value, onChange }: ResolutionFieldsProps) {
  return (
    <>
      <Select
        aria-label="Resolution"
        value={value.resolution}
        onChange={(event) => onChange({ ...value, resolution: event.target.value })}
      >
        <option value="">Choose a resolution…</option>
        <option value="completed">Completed</option>
        <option value="duplicate">Duplicate</option>
        <option value="wont_do">Won’t do</option>
        <option value="cancelled">Cancelled</option>
      </Select>
      {needsDuplicateOf(transition, value) ? (
        // Appears while the keyboard is still in the list above.
        <CardPicker
          workspaceId={task.workspace_id}
          label="Duplicate of"
          excludeIds={[task.id]}
          autoFocus={false}
          onChange={(duplicateOf) => onChange({ ...value, duplicateOf })}
        />
      ) : null}
    </>
  );
}
