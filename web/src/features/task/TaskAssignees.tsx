import { useState } from "react";
import { useMutation, useQueryClient } from "@tanstack/react-query";
import { ApiError, getSessionIdentity, triageTasks, updateTask, type Task } from "@/lib/api";
import { useToast } from "@/components/feedback/Toast";
import { Button } from "@/components/ui/Button";
import { initialsOf } from "@/lib/format";
import { AssigneePicker } from "@/features/board/AssigneePicker";

/** Who works on the card, and the way to change it. Each choice saves at once. */
export function TaskAssignees({
  task,
  nameOf,
  defaultOpen = false,
}: {
  task: Task;
  nameOf: (id: string) => string;
  /** Shows the member search at once. */
  defaultOpen?: boolean;
}) {
  const queryClient = useQueryClient();
  const toast = useToast();
  const [open, setOpen] = useState(defaultOpen);
  const assigned = task.assignee_ids ?? [];
  const me = getSessionIdentity()?.id;

  const save = useMutation({
    mutationFn: async (ids: string[]): Promise<Task> => {
      if (task.triage_state === "pending" && ids.length > 0) {
        // Only a triage decision puts a waiting card on its board.
        const { results } = await triageTasks({ action: "assign", task_ids: [task.id], assignee_ids: ids });
        const result = results[0];
        if (!result?.task) throw new Error(result?.error ?? "The card was not assigned");
        return result.task;
      }
      return updateTask(task.id, { assignee_ids: ids }, task.version);
    },
    onSuccess: (updated) => {
      queryClient.setQueryData(["task", task.id], updated);
      toast({ variant: "success", title: "Assignees updated" });
    },
    onError: (error: unknown) => {
      const changed = error instanceof ApiError && error.code === "concurrency_conflict";
      toast({
        variant: "error",
        title: "Could not change the assignees",
        description: changed
          ? "Someone else changed this card. It is up to date now; please try again."
          : error instanceof Error
            ? error.message
            : undefined,
      });
    },
    onSettled: () => {
      for (const key of [["task", task.id], ["board-snapshot"], ["tasks"], ["triage"]]) {
        void queryClient.invalidateQueries({ queryKey: key });
      }
    },
  });

  const toggle = (id: string) => {
    if (save.isPending) return;
    save.mutate(assigned.includes(id) ? assigned.filter((other) => other !== id) : [...assigned, id]);
  };

  return (
    <div>
      <p className="text-[10px] uppercase tracking-wide text-slate-500">Assignees</p>
      <div className="mt-1 flex flex-wrap items-center gap-1.5">
        {assigned.length === 0 ? <span className="text-xs text-slate-500">Unassigned</span> : null}
        {assigned.map((id) => (
          <span
            key={id}
            title={nameOf(id)}
            className="inline-flex items-center gap-1 rounded-full border border-slate-700 bg-slate-800 px-1.5 py-0.5 text-xs text-slate-300"
          >
            <span className="flex h-4 w-4 items-center justify-center rounded-full bg-indigo-600/40 text-[9px] font-semibold text-indigo-200">
              {initialsOf(nameOf(id))}
            </span>
            <span className="max-w-24 truncate">{nameOf(id)}</span>
          </span>
        ))}
        {me && !assigned.includes(me) ? (
          <Button size="sm" variant="ghost" disabled={save.isPending} onClick={() => toggle(me)}>
            Assign to me
          </Button>
        ) : null}
        <Button size="sm" variant="outline" aria-expanded={open} onClick={() => setOpen((value) => !value)}>
          {open ? "Done" : "Change assignees"}
        </Button>
      </div>
      {task.assignees_without_access?.length ? (
        <p role="status" className="mt-1 break-words text-xs text-amber-300">
          {task.assignees_without_access.map(nameOf).join(", ")} cannot see this card: no role covers it. An administrator can give
          access in the settings.
        </p>
      ) : null}
      <AssigneePicker open={open} selectedIds={assigned} onToggle={toggle} />
    </div>
  );
}
