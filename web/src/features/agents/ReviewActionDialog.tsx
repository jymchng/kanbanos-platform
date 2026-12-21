import { useEffect, useMemo, useState } from "react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { ApiError, getTaskTransitions, recordReviewVerdict, transitionTask } from "@/lib/api";
import { Badge, stateVariant } from "@/components/ui/Badge";
import { Button } from "@/components/ui/Button";
import { Dialog } from "@/components/ui/Dialog";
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
  const [summary, setSummary] = useState("");

  const transitionsQuery = useQuery({
    queryKey: ["task-transitions", item.id],
    queryFn: () => getTaskTransitions(item.id),
  });

  const ranked = useMemo(
    () => rankReviewTransitions(transitionsQuery.data ?? [], action),
    [transitionsQuery.data, action],
  );

  // Suggest the best transition but never force a move: "" keeps the state.
  useEffect(() => {
    if (!selectedKey && ranked.length > 0) setSelectedKey(ranked[0].key);
  }, [ranked, selectedKey]);

  const summaryRequired = action === "request_changes";
  const summaryMissing = summaryRequired && summary.trim() === "";

  const invalidate = () => {
    void queryClient.invalidateQueries({ queryKey: ["task", item.id] });
    void queryClient.invalidateQueries({ queryKey: ["task-transitions", item.id] });
    void queryClient.invalidateQueries({ queryKey: ["task-history", item.id] });
    void queryClient.invalidateQueries({ queryKey: ["task-reviews", item.id] });
    void queryClient.invalidateQueries({ queryKey: ["review-queue"] });
    void queryClient.invalidateQueries({ queryKey: ["board-snapshot"] });
    void queryClient.invalidateQueries({ queryKey: ["tasks"] });
  };

  const mutation = useMutation({
    // The verdict is the core action; the workflow move is a best-effort
    // follow-up so a guard failure cannot lose the recorded review.
    mutationFn: async (): Promise<{ transitionError?: unknown }> => {
      await recordReviewVerdict(item.id, action, summary.trim() || undefined);
      if (!selectedKey) return {};
      try {
        await transitionTask(item.id, selectedKey, summary.trim() || undefined);
        return {};
      } catch (transitionError) {
        return { transitionError };
      }
    },
    onSuccess: (result) => {
      invalidate();
      if (result.transitionError) {
        toast({
          variant: "error",
          title: "Verdict saved, but the task did not move",
          description: errorText(result.transitionError),
        });
      } else {
        toast({
          variant: "success",
          title: action === "approve" ? "Review approved" : "Changes requested",
          description: selectedKey ? "Verdict recorded and the task transitioned." : "Verdict recorded.",
        });
      }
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
          {item.requestedFromMe ? <Badge variant="amber">requested from me</Badge> : null}
          <span className="ml-auto font-mono text-[10px] text-slate-500">{item.id.slice(0, 8)}</span>
        </div>

        <label className="block text-sm">
          <span className="mb-1 flex items-center gap-1 text-xs font-medium uppercase tracking-wide text-slate-400">
            Summary
            {summaryRequired ? (
              <span className="text-red-400" aria-hidden="true">
                *
              </span>
            ) : (
              <span className="font-normal normal-case text-slate-500">(optional)</span>
            )}
          </span>
          <Textarea
            data-autofocus
            rows={3}
            maxLength={5000}
            value={summary}
            onChange={(event) => setSummary(event.target.value)}
            onKeyDown={(event) => {
              if (event.key === "Enter" && (event.metaKey || event.ctrlKey) && !summaryMissing) {
                event.preventDefault();
                mutation.mutate();
              }
            }}
            placeholder={
              action === "approve" ? "What did you verify? (optional)" : "What needs to change before this can land?"
            }
            aria-invalid={summaryMissing}
            aria-describedby={summaryMissing ? "review-summary-required" : undefined}
          />
          {summaryMissing ? (
            <span id="review-summary-required" className="mt-1 block text-[11px] text-red-400">
              A summary is required when requesting changes.
            </span>
          ) : (
            <span className="mt-1 block text-[11px] text-slate-500">
              Stored on the review record. ⌘/Ctrl + Enter submits.
            </span>
          )}
        </label>

        <div className="block text-sm">
          <div className="mb-1 flex items-center justify-between">
            <span className="text-xs font-medium uppercase tracking-wide text-slate-400">Workflow move</span>
            {!transitionsQuery.isLoading && !transitionsQuery.isError && ranked.length === 0 ? (
              <button
                type="button"
                onClick={() => onOpenTask(item.id)}
                className="text-[11px] text-indigo-300 hover:text-indigo-200 hover:underline"
              >
                Open task
              </button>
            ) : null}
          </div>
          {transitionsQuery.isLoading ? (
            <Skeleton className="h-9 w-full" />
          ) : transitionsQuery.isError ? (
            <div className="flex items-center gap-2 rounded-md border border-red-900/60 bg-red-950/30 px-2.5 py-1.5 text-[11px] text-red-200">
              <span className="min-w-0 flex-1">Could not load transitions: {errorText(transitionsQuery.error)}</span>
              <button
                type="button"
                onClick={() => void transitionsQuery.refetch()}
                className="shrink-0 text-red-100 underline hover:no-underline"
              >
                Retry
              </button>
            </div>
          ) : (
            <>
              <Select value={selectedKey} onChange={(event) => setSelectedKey(event.target.value)}>
                <option value="">Do not move the task</option>
                {ranked.map((transition, index) => (
                  <option key={transition.key} value={transition.key}>
                    {transition.label || transition.key} → {transition.to}
                    {index === 0 ? " (suggested)" : ""}
                  </option>
                ))}
              </Select>
              {ranked.length === 0 ? (
                <span className="mt-1 block text-[11px] text-slate-500">
                  No transition is available from this state; the verdict is still recorded.
                </span>
              ) : null}
            </>
          )}
        </div>

        <div className="flex justify-end gap-2">
          <Button variant="ghost" size="sm" onClick={onClose}>
            Cancel
          </Button>
          <Button
            size="sm"
            variant={action === "approve" ? "primary" : "destructive"}
            disabled={summaryMissing || mutation.isPending}
            onClick={() => mutation.mutate()}
          >
            {mutation.isPending ? "Submitting…" : action === "approve" ? "Approve" : "Request changes"}
          </Button>
        </div>
      </div>
    </Dialog>
  );
}
