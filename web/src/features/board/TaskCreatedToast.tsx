import { useLocation, useNavigate } from "react-router-dom";
import { useMutation, useQueryClient } from "@tanstack/react-query";
import { triageTasks, type Task } from "@/lib/api";
import { useTerminology } from "@/lib/terminology";
import { Toast, type ToastAction } from "@/components/ui/Toast";
import { withDrawerTask } from "./boardTaskParam";

export interface TaskCreatedToastProps {
  task: Task;
  workspaceId: string;
  onDismiss: () => void;
}

/** Says where a new card went: it can be opened, or put on its board when it waits in triage. */
export function TaskCreatedToast({ task, workspaceId, onDismiss }: TaskCreatedToastProps) {
  const terms = useTerminology();
  const navigate = useNavigate();
  const { pathname, search } = useLocation();
  const queryClient = useQueryClient();

  const accept = useMutation({
    mutationFn: async () => {
      const { results } = await triageTasks({ action: "accept", task_ids: [task.id] });
      if (!results[0]?.task) throw new Error(results[0]?.error ?? "The server did not accept the card");
    },
    onSettled: () => {
      for (const key of [["task", task.id], ["board-snapshot"], ["tasks"], ["triage"]]) {
        void queryClient.invalidateQueries({ queryKey: key });
      }
    },
  });

  // Boards and the task list open a card in place, so the user keeps the view.
  const open = () => {
    const base = `/workspaces/${workspaceId}`;
    const stays = pathname.startsWith(`${base}/boards/`) || pathname === `${base}/tasks`;
    const params = withDrawerTask(new URLSearchParams(stays ? search : ""), task.id);
    navigate(`${stays ? pathname : `${base}/tasks`}?${params}`);
    onDismiss();
  };

  const name = `${terms.task} #${task.number}`;
  const waits = task.triage_state === "pending" && !accept.isSuccess;
  const actions: ToastAction[] = [{ label: "Open", onClick: open }];
  if (waits && task.board_id) {
    actions.push({
      label: accept.isPending ? "Putting on board…" : "Put on board",
      onClick: () => accept.mutate(),
      disabled: accept.isPending,
    });
  }

  let message = `${name} created`;
  if (accept.isError) message = `${name} is still in triage: ${accept.error.message}`;
  else if (accept.isSuccess) message = `${name} is on the board`;
  else if (waits) message = `${name} created. It waits in triage.`;

  return (
    <Toast
      message={message}
      kind={accept.isError ? "error" : "success"}
      actions={actions}
      durationMs={12_000}
      onDismiss={onDismiss}
    />
  );
}
