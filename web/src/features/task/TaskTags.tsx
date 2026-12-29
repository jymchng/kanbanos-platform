import { useMutation, useQueryClient } from "@tanstack/react-query";
import { ApiError, updateTask, type Task } from "@/lib/api";
import { errText } from "@/lib/errors";
import { useToast } from "@/components/feedback/Toast";
import { Badge } from "@/components/ui/Badge";

/** The tags of a card, whoever set them, each with a way to remove it. */
export function TaskTags({ task }: { task: Task }) {
  const queryClient = useQueryClient();
  const toast = useToast();
  const tags = task.tags ?? [];
  const remove = useMutation({
    mutationFn: (tag: string) => updateTask(task.id, { tags: tags.filter((other) => other !== tag) }, task.version),
    onSuccess: (updated, tag) => {
      queryClient.setQueryData(["task", task.id], updated);
      toast({ variant: "success", title: `Tag "${tag}" removed` });
    },
    onError: (error: unknown, tag) => {
      const changed = error instanceof ApiError && error.code === "concurrency_conflict";
      toast({
        variant: "error",
        title: `Could not remove the tag "${tag}"`,
        description: changed ? "Someone else changed this card. It is up to date now; please try again." : errText(error),
      });
    },
    onSettled: () => {
      for (const key of [["task", task.id], ["board-snapshot"], ["tasks"]]) {
        void queryClient.invalidateQueries({ queryKey: key });
      }
    },
  });

  return (
    <div>
      <p className="text-[10px] uppercase tracking-wide text-slate-500">Tags</p>
      {tags.length === 0 ? <p className="mt-1 text-xs text-slate-500">None</p> : (
        <ul className="mt-1 flex flex-wrap gap-1.5">
          {tags.map((tag) => (
            <li key={tag} className="max-w-full">
              <Badge variant="slate" className="max-w-full py-0 pr-0">
                <span className="truncate">{tag}</span>
                <button
                  type="button"
                  aria-label={`Remove tag ${tag}`}
                  disabled={remove.isPending}
                  onClick={() => remove.mutate(tag)}
                  className="ml-1 flex h-6 w-6 shrink-0 items-center justify-center text-sm leading-none text-slate-400 hover:text-slate-100 disabled:opacity-50"
                >
                  ×
                </button>
              </Badge>
            </li>
          ))}
        </ul>
      )}
    </div>
  );
}
