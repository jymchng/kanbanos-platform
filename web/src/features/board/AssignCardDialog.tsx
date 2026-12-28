import { useQuery } from "@tanstack/react-query";
import { getTask, type Card } from "@/lib/api";
import { Button } from "@/components/ui/Button";
import { Dialog } from "@/components/ui/Dialog";
import { TaskAssignees } from "@/features/task/TaskAssignees";

export interface AssignCardDialogProps {
  card: Card;
  nameOf: (id: string) => string;
  onClose: () => void;
}

/** Changes who works on a card without opening it. */
export function AssignCardDialog({ card, nameOf, onClose }: AssignCardDialogProps) {
  const task = useQuery({
    queryKey: ["task", card.id],
    queryFn: ({ signal }) => getTask(card.id, signal),
  });
  return (
    <Dialog open onClose={onClose} title={`Assign #${card.number} - ${card.title}`} widthClassName="max-w-sm">
      {task.data ? (
        <TaskAssignees task={task.data} nameOf={nameOf} defaultOpen />
      ) : task.isError ? (
        <p role="alert" className="text-xs text-red-400">
          Could not load the card.{" "}
          <Button size="sm" variant="outline" onClick={() => void task.refetch()}>
            Retry
          </Button>
        </p>
      ) : (
        <p className="text-xs text-slate-500">Loading…</p>
      )}
    </Dialog>
  );
}
