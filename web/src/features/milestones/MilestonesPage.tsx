import { useState } from "react";
import { Link, useParams } from "react-router-dom";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import {
  createMilestone,
  deleteMilestone,
  listMilestones,
  updateMilestone,
  type Milestone,
} from "@/lib/api";
import { Badge } from "@/components/ui/Badge";
import { Button } from "@/components/ui/Button";
import { Card } from "@/components/ui/Card";
import { EmptyState } from "@/components/ui/EmptyState";
import { ErrorState } from "@/components/ui/ErrorState";
import { Input } from "@/components/ui/Input";
import { SkeletonList } from "@/components/ui/Skeleton";
import { formatDate, formatNumber, formatPercent } from "@/lib/format";

export function milestonePercent(m: Pick<Milestone, "total" | "closed">): number {
  return m.total === 0 ? 0 : Math.round((m.closed / m.total) * 100);
}

export function MilestoneProgress({ milestone }: { milestone: Milestone }) {
  const percent = milestonePercent(milestone);
  return (
    <div className="min-w-0 flex-1">
      <div className="flex items-center justify-between text-[10px] uppercase tracking-wide text-slate-500">
        <span>
          {formatNumber(milestone.closed)} closed · {formatNumber(milestone.open)} open
        </span>
        <span className="tabular-nums">{formatPercent(percent)}</span>
      </div>
      <div
        className="mt-1 h-1.5 overflow-hidden rounded bg-slate-800"
        role="progressbar"
        aria-label={`${milestone.name} progress`}
        aria-valuenow={percent}
        aria-valuemin={0}
        aria-valuemax={100}
      >
        <div className="h-full bg-emerald-500" style={{ width: `${percent}%` }} />
      </div>
    </div>
  );
}

export default function MilestonesPage() {
  const { workspaceId = "" } = useParams();
  const queryClient = useQueryClient();
  const [name, setName] = useState("");
  const [version, setVersion] = useState("");
  const [due, setDue] = useState("");

  const milestonesQuery = useQuery({
    queryKey: ["milestones", workspaceId],
    queryFn: ({ signal }) => listMilestones(workspaceId, signal),
    enabled: workspaceId !== "",
  });

  const invalidate = () => {
    void queryClient.invalidateQueries({ queryKey: ["milestones"] });
    void queryClient.invalidateQueries({ queryKey: ["milestone-notes"] });
    void queryClient.invalidateQueries({ queryKey: ["tasks"] });
  };

  const createMutation = useMutation({
    mutationFn: () =>
      createMilestone({
        workspace_id: workspaceId,
        name: name.trim(),
        version: version.trim(),
        due_date: due ? new Date(`${due}T00:00:00`).toISOString() : null,
      }),
    onSuccess: () => {
      setName("");
      setVersion("");
      setDue("");
      invalidate();
    },
  });
  const [actionError, setActionError] = useState<string | null>(null);
  const reportFailure = (action: string, milestone: Milestone, error: unknown) =>
    setActionError(`Could not ${action} ${milestone.name}: ${error instanceof Error ? error.message : "unknown error"}`);
  const closeMutation = useMutation({
    // The PUT replaces every field: anything left out here would be erased.
    mutationFn: (milestone: Milestone) =>
      updateMilestone(milestone.id, {
        name: milestone.name,
        version: milestone.version,
        description: milestone.description,
        due_date: milestone.due_date,
        closed: !milestone.closed_at,
      }),
    onMutate: () => setActionError(null),
    onSuccess: invalidate,
    onError: (error, milestone) => reportFailure(milestone.closed_at ? "reopen" : "close", milestone, error),
  });
  const deleteMutation = useMutation({
    mutationFn: (milestone: Milestone) => deleteMilestone(milestone.id),
    onMutate: () => setActionError(null),
    onSuccess: invalidate,
    onError: (error, milestone) => reportFailure("delete", milestone, error),
  });

  const milestones = milestonesQuery.data ?? [];

  return (
    <div className="mx-auto max-w-5xl space-y-4 px-4 py-6 md:px-6">
      <div className="flex flex-wrap items-center gap-3 border-b border-slate-800 pb-2">
        <h1 className="text-sm font-bold uppercase tracking-[0.12em] text-slate-200">Milestones &amp; releases</h1>
        <Badge variant="slate">{formatNumber(milestones.length)}</Badge>
      </div>

      <Card className="p-4">
        <h2 className="mb-2 text-xs font-semibold uppercase tracking-wide text-slate-400">New milestone</h2>
        <form
          className="flex flex-wrap items-end gap-2"
          onSubmit={(event) => {
            event.preventDefault();
            if (name.trim()) createMutation.mutate();
          }}
        >
          <label className="min-w-48 flex-1 text-xs text-slate-400">
            Name
            <Input className="mt-1" value={name} onChange={(event) => setName(event.target.value)} placeholder="1.1 release" />
          </label>
          <label className="w-32 text-xs text-slate-400">
            Version
            <Input className="mt-1" value={version} onChange={(event) => setVersion(event.target.value)} placeholder="v1.1.0" />
          </label>
          <label className="w-40 text-xs text-slate-400">
            Due date
            <Input className="mt-1" type="date" value={due} onChange={(event) => setDue(event.target.value)} />
          </label>
          <Button type="submit" disabled={!name.trim() || createMutation.isPending}>
            {createMutation.isPending ? "Creating…" : "Create"}
          </Button>
        </form>
        {createMutation.isError ? (
          <p role="alert" className="mt-2 text-xs text-red-400">
            Could not create the milestone: {createMutation.error instanceof Error ? createMutation.error.message : "unknown error"}
          </p>
        ) : null}
      </Card>

      {actionError ? (
        <p role="alert" className="text-xs text-red-400">
          {actionError}
        </p>
      ) : null}

      {milestonesQuery.isLoading ? (
        <SkeletonList rows={3} />
      ) : milestonesQuery.isError ? (
        <ErrorState title="Could not load milestones" onRetry={() => void milestonesQuery.refetch()} />
      ) : milestones.length === 0 ? (
        <EmptyState title="No milestones yet" description="Group cards into a release to track its progress." />
      ) : (
        <ul className="space-y-2">
          {milestones.map((milestone) => (
            <li key={milestone.id}>
              <Card className="flex flex-wrap items-center gap-3 p-3">
                <div className="min-w-0">
                  <Link
                    to={`/workspaces/${workspaceId}/milestones/${milestone.id}`}
                    className="truncate text-sm font-semibold text-slate-100 hover:text-indigo-300"
                  >
                    {milestone.name}
                  </Link>
                  <p className="text-[11px] text-slate-500">
                    {milestone.version ? `${milestone.version} · ` : ""}
                    due {formatDate(milestone.due_date) || "none"}
                  </p>
                </div>
                {milestone.closed_at ? <Badge variant="green">closed</Badge> : null}
                {milestone.overdue ? <Badge variant="red">overdue</Badge> : null}
                <MilestoneProgress milestone={milestone} />
                <Button
                  size="sm"
                  variant="ghost"
                  onClick={() => closeMutation.mutate(milestone)}
                  disabled={closeMutation.isPending}
                >
                  {milestone.closed_at ? "Reopen" : "Close"}
                </Button>
                <Button
                  size="sm"
                  variant="ghost"
                  className="text-red-400 hover:text-red-300"
                  onClick={() => deleteMutation.mutate(milestone)}
                  disabled={deleteMutation.isPending}
                >
                  Delete
                </Button>
              </Card>
            </li>
          ))}
        </ul>
      )}
    </div>
  );
}
