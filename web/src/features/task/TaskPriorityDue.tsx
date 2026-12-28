import { useEffect, useRef, useState, type FormEvent } from "react";
import type { Task, UpdateTaskInput } from "@/lib/api";
import { Button } from "@/components/ui/Button";
import { Input } from "@/components/ui/Input";
import { Select } from "@/components/ui/Select";
import { dateInputToISO, formatDateInput } from "@/lib/dateInput";

const PRIORITIES = ["critical", "high", "medium", "low"];

/** Changes the priority and the due date of a card; both save together. */
export function TaskPriorityDue({
  task,
  pending,
  onSave,
}: {
  task: Pick<Task, "priority" | "due_date">;
  pending: boolean;
  onSave: (input: UpdateTaskInput) => void;
}) {
  const storedPriority = task.priority ?? "";
  const storedDue = formatDateInput(task.due_date);
  const [priority, setPriority] = useState(storedPriority);
  const [due, setDue] = useState(storedDue);
  const formRef = useRef<HTMLFormElement>(null);
  const focusPriority = () => formRef.current?.querySelector("select")?.focus();
  useEffect(() => setPriority(storedPriority), [storedPriority]);
  useEffect(() => setDue(storedDue), [storedDue]);
  const changed = priority !== storedPriority || due !== storedDue;

  const reset = () => {
    focusPriority();
    setPriority(storedPriority);
    setDue(storedDue);
  };
  const submit = (event: FormEvent) => {
    event.preventDefault();
    if (!changed || pending) return;
    // The buttons go away once it is saved and would take the focus along.
    focusPriority();
    onSave({
      ...(priority !== storedPriority && { priority }),
      ...(due !== storedDue && (due ? { due_date: dateInputToISO(due) } : { clear_due_date: true })),
    });
  };

  return (
    <form ref={formRef} onSubmit={submit} className="flex flex-wrap items-end gap-x-4 gap-y-3">
      <label className="flex flex-col text-[10px] uppercase tracking-wide text-slate-500">
        Priority
        <Select className="mt-1 w-36" value={priority} onChange={(event) => setPriority(event.target.value)}>
          {PRIORITIES.includes(storedPriority) ? null : <option value={storedPriority}>{storedPriority || "None"}</option>}
          {PRIORITIES.map((value) => (
            <option key={value} value={value}>
              {value}
            </option>
          ))}
        </Select>
      </label>
      <label className="flex flex-col text-[10px] uppercase tracking-wide text-slate-500">
        Due date
        <Input type="date" className="mt-1 w-40" value={due} onChange={(event) => setDue(event.target.value)} />
      </label>
      {changed ? (
        <div className="flex gap-2">
          <Button type="submit" size="sm" disabled={pending}>
            {pending ? "Saving…" : "Save"}
          </Button>
          <Button type="button" size="sm" variant="ghost" disabled={pending} onClick={reset}>
            Cancel
          </Button>
        </div>
      ) : null}
    </form>
  );
}
