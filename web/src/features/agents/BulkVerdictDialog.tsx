import { useState } from "react";
import { useMutation, useQueryClient } from "@tanstack/react-query";
import { ApiError, recordReviewVerdict, ReviewVerdict } from "@/lib/api";
import { Badge } from "@/components/ui/Badge";
import { Button } from "@/components/ui/Button";
import { Dialog } from "@/components/ui/Dialog";
import { Textarea } from "@/components/ui/Textarea";
import { useToast } from "@/components/feedback/Toast";
import { cn } from "@/components/ui/cn";
import { formatNumber } from "@/lib/format";
import type { ReviewItem } from "./reviewHelpers";

export interface BulkVerdictDialogProps {
  /** The selected items. Shrinks as verdicts succeed. */
  items: ReviewItem[];
  onClose: () => void;
  /** Reports which ids landed and which stay selected for a retry. */
  onSettled: (succeeded: string[], failed: string[]) => void;
}

interface BulkFailure {
  id: string;
  title: string;
  error: string;
}

interface BulkOutcome {
  succeeded: string[];
  failed: BulkFailure[];
}

function errorText(error: unknown): string {
  if (error instanceof ApiError) return `${error.message} (${error.code})`;
  if (error instanceof Error) return error.message;
  return "Unknown error";
}

export function BulkVerdictDialog({ items, onClose, onSettled }: BulkVerdictDialogProps) {
  const queryClient = useQueryClient();
  const toast = useToast();
  const [verdict, setVerdict] = useState<ReviewVerdict>("approve");
  const [summary, setSummary] = useState("");
  const [outcome, setOutcome] = useState<BulkOutcome | null>(null);

  const summaryMissing = verdict === "request_changes" && summary.trim() === "";
  const retryIds = outcome?.failed.map((failure) => failure.id) ?? [];
  const targetIds = retryIds.length > 0 ? retryIds : items.map((item) => item.id);
  const targetCount = targetIds.length;

  const mutation = useMutation({
    mutationFn: async (ids: string[]): Promise<BulkOutcome> => {
      const targets = items.filter((item) => ids.includes(item.id));
      const results = await Promise.allSettled(
        targets.map(async (item) => {
          await recordReviewVerdict(item.id, verdict, summary.trim() || undefined);
          return item.id;
        }),
      );
      const succeeded: string[] = [];
      const failed: BulkFailure[] = [];
      results.forEach((result, index) => {
        if (result.status === "fulfilled") {
          succeeded.push(result.value);
          return;
        }
        failed.push({
          id: targets[index].id,
          title: targets[index].title,
          error: errorText(result.reason),
        });
      });
      return { succeeded, failed };
    },
    onSuccess: (result) => {
      setOutcome(result);
      void queryClient.invalidateQueries({ queryKey: ["review-queue"] });
      void queryClient.invalidateQueries({ queryKey: ["task-reviews"] });
      void queryClient.invalidateQueries({ queryKey: ["task"] });
      void queryClient.invalidateQueries({ queryKey: ["tasks"] });
      void queryClient.invalidateQueries({ queryKey: ["board-snapshot"] });
      onSettled(
        result.succeeded,
        result.failed.map((failure) => failure.id),
      );
      if (result.failed.length === 0) {
        toast({
          variant: "success",
          title: `${formatNumber(result.succeeded.length)} verdict${result.succeeded.length === 1 ? "" : "s"} recorded`,
          description: verdict === "approve" ? "Approved with the shared summary." : "Changes requested with the shared summary.",
        });
        onClose();
        return;
      }
      toast({
        variant: "error",
        title: `Partial failure: ${formatNumber(result.succeeded.length)} of ${formatNumber(result.succeeded.length + result.failed.length)} recorded`,
        description: `${formatNumber(result.failed.length)} task${result.failed.length === 1 ? "" : "s"} kept selected for retry. ${result.failed[0]?.error ?? ""}`,
      });
    },
    onError: (error: unknown) => {
      toast({ variant: "error", title: "Bulk verdict failed", description: errorText(error) });
    },
  });

  const apply = () => {
    if (targetCount === 0 || summaryMissing) return;
    mutation.mutate(targetIds);
  };

  return (
    <Dialog open onClose={onClose} title={`Bulk verdict · ${formatNumber(items.length)} selected`} widthClassName="max-w-lg">
      <div className="space-y-4">
        <div className="flex flex-wrap items-center gap-2">
          {(["approve", "request_changes"] as const).map((value) => (
            <button
              key={value}
              type="button"
              aria-pressed={verdict === value}
              onClick={() => setVerdict(value)}
              className={cn(
                "rounded-md border px-2.5 py-1 text-xs font-medium transition-colors",
                verdict === value
                  ? value === "approve"
                    ? "border-emerald-600 bg-emerald-600/20 text-emerald-200"
                    : "border-red-600 bg-red-600/20 text-red-200"
                  : "border-slate-700 text-slate-400 hover:bg-slate-800 hover:text-slate-200",
              )}
            >
              {value === "approve" ? "Approve" : "Request changes"}
            </button>
          ))}
          <span className="ml-auto text-[11px] text-slate-500">
            One verdict per task through <code>POST /tasks/{"{id}"}/review-verdicts</code>
          </span>
        </div>

        <label className="block text-sm">
          <span className="mb-1 flex items-center gap-1 text-xs font-medium uppercase tracking-wide text-slate-400">
            Shared summary
            {verdict === "request_changes" ? (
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
              if (event.key === "Enter" && (event.metaKey || event.ctrlKey)) {
                event.preventDefault();
                apply();
              }
            }}
            placeholder={
              verdict === "approve"
                ? "What did you verify across these tasks? (optional)"
                : "What needs to change on each of these tasks?"
            }
            aria-invalid={summaryMissing}
          />
          {summaryMissing ? (
            <span className="mt-1 block text-[11px] text-red-400">
              A shared summary is required when requesting changes.
            </span>
          ) : (
            <span className="mt-1 block text-[11px] text-slate-500">
              Recorded on every selected task. ⌘/Ctrl + Enter applies.
            </span>
          )}
        </label>

        {outcome && outcome.failed.length > 0 ? (
          <div className="rounded-md border border-red-900/60 bg-red-950/30 p-2.5">
            <p className="text-xs font-medium text-red-200">
              {formatNumber(outcome.failed.length)} failed · {formatNumber(outcome.succeeded.length)} recorded
            </p>
            <ul className="mt-1 space-y-1">
              {outcome.failed.map((failure) => (
                <li key={failure.id} className="flex items-start gap-2 text-[11px] text-red-200/90">
                  <Badge variant="red" className="mt-0.5 shrink-0">
                    failed
                  </Badge>
                  <span className="min-w-0">
                    <span className="block truncate text-red-100">{failure.title}</span>
                    <span className="block text-red-300/80">{failure.error}</span>
                  </span>
                </li>
              ))}
            </ul>
          </div>
        ) : null}

        <div className="flex items-center justify-end gap-2">
          <Button variant="ghost" size="sm" onClick={onClose}>
            Close
          </Button>
          <Button
            size="sm"
            variant={verdict === "approve" ? "primary" : "destructive"}
            disabled={summaryMissing || mutation.isPending || targetCount === 0}
            onClick={apply}
          >
            {mutation.isPending
              ? "Applying…"
              : retryIds.length > 0
                ? `Retry ${formatNumber(targetCount)} failed`
                : `Apply to ${formatNumber(targetCount)}`}
          </Button>
        </div>
      </div>
    </Dialog>
  );
}
