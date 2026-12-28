import { useState } from "react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import {
  createWorklog,
  deleteWorklog,
  listIdentitiesByIds,
  listWorklogs,
  updateWorklog,
  Worklog,
} from "@/lib/api";
import { Button } from "@/components/ui/Button";
import { Input } from "@/components/ui/Input";
import { formatDay, formatUnit } from "@/lib/format";

export interface TaskWorklogsProps {
  taskId: string;
}

function hm(minutes: number): string {
  if (!Number.isFinite(minutes) || minutes <= 0) return formatUnit(0, "minute");
  const hours = Math.floor(minutes / 60);
  const rest = minutes % 60;
  const restLabel = formatUnit(rest, "minute");
  return hours > 0 ? `${formatUnit(hours, "hour")} ${restLabel}` : restLabel;
}

function today(): string {
  return new Date().toISOString().slice(0, 10);
}

/** Estimate-vs-spent summary, per-day breakdown and editable worklog entries. */
export function TaskWorklogs({ taskId }: TaskWorklogsProps) {
  const queryClient = useQueryClient();
  const [workDate, setWorkDate] = useState(today);
  const [minutes, setMinutes] = useState("30");
  const [note, setNote] = useState("");
  const [editing, setEditing] = useState<Worklog | null>(null);
  const [error, setError] = useState<string | null>(null);

  const query = useQuery({
    queryKey: ["worklogs", taskId],
    queryFn: ({ signal }) => listWorklogs(taskId, {}, signal),
  });
  const authorIds = [...new Set((query.data?.items ?? []).map((entry) => entry.author_id))].sort();
  const authors = useQuery({
    queryKey: ["identities-by-ids", authorIds],
    queryFn: ({ signal }) => listIdentitiesByIds(authorIds, signal),
    enabled: authorIds.length > 0,
    staleTime: 5 * 60_000,
  });
  const authorName = (id: string) => {
    const author = authors.data?.find((identity) => identity.id === id);
    return author ? author.display_name || author.username : authors.isPending ? "…" : "Unknown member";
  };
  const invalidate = () => queryClient.invalidateQueries({ queryKey: ["worklogs", taskId] });
  const reset = () => {
    setEditing(null);
    setWorkDate(today());
    setMinutes("30");
    setNote("");
  };

  const save = useMutation({
    mutationFn: () => {
      const input = { work_date: workDate, minutes: Number(minutes) || 0, note: note.trim() };
      return editing ? updateWorklog(taskId, editing.id, input) : createWorklog(taskId, input);
    },
    onSuccess: () => {
      setError(null);
      reset();
      void invalidate();
    },
    onError: (e: unknown) => setError(e instanceof Error ? e.message : "Could not save the worklog"),
  });
  const remove = useMutation({
    mutationFn: (worklogId: string) => deleteWorklog(taskId, worklogId),
    onSuccess: () => {
      setError(null);
      void invalidate();
    },
    onError: (e: unknown) => setError(e instanceof Error ? e.message : "Could not delete the worklog"),
  });

  const startEdit = (entry: Worklog) => {
    setEditing(entry);
    setWorkDate(entry.work_date);
    setMinutes(String(entry.minutes));
    setNote(entry.note ?? "");
  };

  const page = query.data;
  return (
    <div className="space-y-2">
      <p className="font-mono text-[10px] font-bold uppercase tracking-label text-slate-500">Worklogs</p>
      {query.isError ? (
        <p className="text-xs text-red-300">Could not load worklogs.</p>
      ) : page ? (
        <>
          <div className="grid grid-cols-3 gap-2 text-center">
            {[
              ["Estimate", page.summary.estimate_minutes],
              ["Spent", page.summary.spent_minutes],
              ["Remaining", page.summary.remaining_minutes],
            ].map(([label, value]) => (
              <div key={label} className="rounded border border-slate-800 bg-slate-900/50 px-2 py-1">
                <p className="font-mono text-[9px] uppercase tracking-wide text-slate-500">{label}</p>
                <p className={`font-mono text-sm ${label === "Remaining" && Number(value) < 0 ? "text-red-300" : "text-slate-200"}`}>
                  {hm(Number(value))}
                </p>
              </div>
            ))}
          </div>
          {page.summary.by_day.length > 0 ? (
            <div className="flex flex-wrap gap-1" aria-label="Spent time per day">
              {page.summary.by_day.map((day) => (
                <span key={day.date} className="rounded border border-slate-800 px-1.5 py-0.5 font-mono text-[10px] text-slate-400">
                  {formatDay(day.date)} · {hm(day.minutes)}
                </span>
              ))}
            </div>
          ) : null}

          <div className="grid gap-1.5 rounded border border-slate-800 p-2 sm:grid-cols-[8rem_6rem_1fr_auto]">
            <Input aria-label="Worklog date" type="date" value={workDate} onChange={(e) => setWorkDate(e.target.value)} />
            <Input
              aria-label="Worklog minutes"
              type="number"
              min={1}
              max={1440}
              value={minutes}
              onChange={(e) => setMinutes(e.target.value)}
            />
            <Input aria-label="Worklog note" placeholder="note (optional)" value={note} onChange={(e) => setNote(e.target.value)} />
            <div className="flex gap-1">
              <Button size="sm" disabled={save.isPending} onClick={() => save.mutate()}>
                {editing ? "Save" : "Log"}
              </Button>
              {editing ? (
                <Button size="sm" variant="ghost" onClick={reset}>
                  Cancel
                </Button>
              ) : null}
            </div>
          </div>

          {page.items.length === 0 ? (
            <p className="text-xs text-slate-500">No time logged yet.</p>
          ) : (
            <ul aria-label="Worklog entries" className="divide-y divide-slate-800 rounded border border-slate-800">
              {page.items.map((entry) => (
                <li key={entry.id} className="flex flex-wrap items-center gap-2 px-2 py-1.5 text-xs">
                  <span className="font-mono text-[10px] text-slate-500">{formatDay(entry.work_date)}</span>
                  <span className="font-mono text-slate-200">{hm(entry.minutes)}</span>
                  <span className="text-[10px] text-slate-500">{authorName(entry.author_id)}</span>
                  {entry.note ? <span className="min-w-0 flex-1 truncate text-slate-400">{entry.note}</span> : <span className="flex-1" />}
                  <Button size="sm" variant="ghost" onClick={() => startEdit(entry)}>
                    Edit
                  </Button>
                  <Button
                    size="sm"
                    variant="ghost"
                    disabled={remove.isPending}
                    onClick={() => remove.mutate(entry.id)}
                  >
                    Delete
                  </Button>
                </li>
              ))}
            </ul>
          )}
        </>
      ) : null}
      {error ? <p role="alert" className="text-xs text-red-300">{error}</p> : null}
    </div>
  );
}
