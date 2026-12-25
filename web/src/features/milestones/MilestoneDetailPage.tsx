import { Link, useParams } from "react-router-dom";
import { useQuery } from "@tanstack/react-query";
import { getMilestoneReleaseNotes } from "@/lib/api";
import { Badge } from "@/components/ui/Badge";
import { ErrorState } from "@/components/ui/ErrorState";
import { SkeletonList } from "@/components/ui/Skeleton";
import { formatDate, formatNumber } from "@/lib/format";
import { MilestoneProgress } from "./MilestonesPage";

function TaskList({ tasks, workspaceId }: { tasks: Array<{ id: string; number: number; title: string; state_key: string }>; workspaceId: string }) {
  if (tasks.length === 0) return <p className="text-xs text-slate-500">Nothing here yet.</p>;
  return (
    <ul className="divide-y divide-slate-800 rounded border border-slate-800">
      {tasks.map((task) => (
        <li key={task.id} className="flex flex-wrap items-center gap-2 px-3 py-1.5 text-xs">
          <Link
            to={`/workspaces/${workspaceId}/tasks?task=${task.id}`}
            className="min-w-0 flex-1 truncate text-slate-200 hover:text-indigo-300"
          >
            <span className="mr-1 font-mono text-slate-500">#{task.number}</span>
            {task.title}
          </Link>
          <span className="font-mono text-[10px] uppercase tracking-wide text-slate-500">{task.state_key}</span>
        </li>
      ))}
    </ul>
  );
}

export default function MilestoneDetailPage() {
  const { workspaceId = "", milestoneId = "" } = useParams();
  const notesQuery = useQuery({
    queryKey: ["milestone-notes", milestoneId],
    queryFn: ({ signal }) => getMilestoneReleaseNotes(milestoneId, signal),
    enabled: milestoneId !== "",
  });

  if (notesQuery.isLoading) {
    return (
      <div className="mx-auto max-w-4xl p-6">
        <SkeletonList rows={4} />
      </div>
    );
  }
  if (notesQuery.isError || !notesQuery.data) {
    return (
      <div className="mx-auto max-w-4xl p-6">
        <ErrorState title="Could not load the milestone" onRetry={() => void notesQuery.refetch()} />
      </div>
    );
  }

  const { milestone, closed, open } = notesQuery.data;
  return (
    <div className="mx-auto max-w-4xl space-y-4 px-4 py-6 md:px-6">
      <div className="flex flex-wrap items-center gap-3 border-b border-slate-800 pb-2">
        <Link to={`/workspaces/${workspaceId}/milestones`} className="text-xs text-indigo-300 hover:text-indigo-200">
          ← Milestones
        </Link>
        <h1 className="text-sm font-bold uppercase tracking-[0.12em] text-slate-200">{milestone.name}</h1>
        {milestone.version ? <Badge variant="slate">{milestone.version}</Badge> : null}
        {milestone.closed_at ? <Badge variant="green">closed</Badge> : null}
        {milestone.overdue ? <Badge variant="red">overdue</Badge> : null}
        <span className="text-xs text-slate-500">due {formatDate(milestone.due_date) || "none"}</span>
      </div>

      <div className="flex items-center gap-3">
        <MilestoneProgress milestone={milestone} />
      </div>

      <section aria-labelledby="release-closed">
        <h2 id="release-closed" className="mb-2 text-xs font-semibold uppercase tracking-wide text-slate-400">
          Release notes · closed ({formatNumber(closed.length)})
        </h2>
        <TaskList tasks={closed} workspaceId={workspaceId} />
      </section>

      <section aria-labelledby="release-open">
        <h2 id="release-open" className="mb-2 text-xs font-semibold uppercase tracking-wide text-slate-400">
          Still open ({formatNumber(open.length)})
        </h2>
        <TaskList tasks={open} workspaceId={workspaceId} />
      </section>
    </div>
  );
}
