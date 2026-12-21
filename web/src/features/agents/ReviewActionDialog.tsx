import { useEffect, useMemo, useState } from "react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { ApiError, getTaskTransitions, transitionTask } from "@/lib/api";
import { Badge, stateVariant } from "@/components/ui/Badge";
import { Button } from "@/components/ui/Button";
import { Dialog } from "@/components/ui/Dialog";
import { EmptyState } from "@/components/ui/EmptyState";
import { ErrorState } from "@/components/ui/ErrorState";
import { Select } from "@/components/ui/Select";
import { Skeleton } from "@/components/ui/Skeleton";
import { Textarea } from "@/components/ui/Textarea";
import { useToast } from "@/components/feedback/Toast";
import { rankReviewTransitions, ReviewAction, ReviewItem } from "./reviewHelpers";

export interface ReviewActionDialogProps {
  item: ReviewItem;
  action: ReviewAction;
  onClose: () => void;
  onDone: () => void;
  onOpenTask: (taskId: string) => void;
}

function errorText(error: unknown): string | undefined {
  if (error instanceof ApiError) return `${error.message} (${error.code})`;
  if (error instanceof Error) return error.message;
  return undefined;
}

export function ReviewActionDialog({ item, action, onClose, onDone, onOpenTask }: ReviewActionDialogProps) {
  const queryClient = useQueryClient();
  const toast = useToast();
  const [selectedKey, setSelectedKey] = useState("");
  const [note, setNote] = useState("");

  const transitionsQuery = useQuery({
    queryKey: ["task-transitions", item.id],
    queryFn: () => getTaskTransitions(item.id),
  });

  const ranked = useMemo(
    () => rankReviewTransitions(transitionsQuery.data ?? [], action),
    [transitionsQuery.data, action],
  );

  useEffect(() => {
    if (!selectedKey && ranked.length > 0) setSelectedKey(ranked[0].key);
  }, [ranked, selectedKey]);

  const mutation = useMutation({
    mutationFn: () => transitionTask(item.id, selectedKey, note.trim() || undefined),
    onSuccess: (updated) => {
      toast({
        variant: "success",
        title: action === "approve" ? "Task approved" : "Changes requested",
        description: `Moved to ${updated.state_key}`,
      });
      void queryClient.invalidateQueries({ queryKey: ["task", item.id] });
      void queryClient.invalidateQueries({ queryKey: ["task-transitions", item.id] });
      void queryClient.invalidateQueries({ queryKey: ["task-history", item.id] });
      void queryClient.invalidateQueries({ queryKey: ["board-snapshot"] });
      void queryClient.invalidateQueries({ queryKey: ["tasks"] });
      onDone();
    },
    onError: (error: unknown) => {
      toast({ variant: "error", title: "Review action failed", description: errorText(error) });
    },
  });

  const title = (
    <span className="flex items-center gap-2">
      {action === "approve" ? "Approve" : "Request changes"}
      <span className="text-slate-500">·</span>
      <span className="truncate text-slate-300">
        {item.number ? `#${item.number} ` : ""}
        {item.title}
      </span>
    </span>
  );

  return (
    <Dialog open onClose={onClose} title={title} widthClassName="max-w-lg">
      <div className="space-y-4">
        <div className="flex flex-wrap items-center gap-2 text-xs text-slate-400">
          <Badge variant={stateVariant(item.stateKey)}>{item.stateKey}</Badge>
          {item.boardName ? <span>{item.boardName}</span> : null}
          <span className="ml-auto font-mono text-[10px] text-slate-500">{item.id.slice(0, 8)}</span>
        </div>

        {transitionsQuery.isLoading ? (
          <Skeleton className="h-20 w-full" />
        ) : transitionsQuery.isError ? (
          <ErrorState
            title="Could not load transitions"
            description={errorText(transitionsQuery.error)}
            onRetry={() => void transitionsQuery.refetch()}
          />
        ) : ranked.length === 0 ? (
          <EmptyState
            title="No transitions available"
            description="This task cannot move from its current state with your permissions."
            action={
              <Button size="sm" variant="outline" onClick={() => onOpenTask(item.id)}>
                Open task
              </Button>
            }
          />
        ) : (
          <>
            <label className="block text-sm">
              <span className="mb-1 block text-xs font-medium uppercase tracking-wide text-slate-400">
                Workflow transition
              </span>
              <Select value={selectedKey} onChange={(event) => setSelectedKey(event.target.value)}>
                {ranked.map((transition, index) => (
                  <option key={transition.key} value={transition.key}>
                    {transition.label || transition.key} → {transition.to}
                    {index === 0 ? " (suggested)" : ""}
                  </option>
                ))}
              </Select>
            </label>
            <label className="block text-sm">
              <span className="mb-1 block text-xs font-medium uppercase tracking-wide text-slate-400">
                Note {action === "approve" ? "(optional)" : ""}
              </span>
              <Textarea
                rows={3}
                value={note}
                onChange={(event) => setNote(event.target.value)}
                placeholder={
                  action === "approve"
                    ? "What did you verify?"
                    : "What needs to change before this can land?"
                }
              />
            </label>
            <div className="flex justify-end gap-2">
              <Button variant="ghost" size="sm" onClick={onClose}>
                Cancel
              </Button>
              <Button
                size="sm"
                variant={action === "approve" ? "primary" : "destructive"}
                disabled={!selectedKey || mutation.isPending}
                onClick={() => mutation.mutate()}
              >
                {mutation.isPending
                  ? "Submitting…"
                  : action === "approve"
                    ? "Approve"
                    : "Request changes"}
              </Button>
            </div>
          </>
        )}
      </div>
    </Dialog>
  );
}
