import { useMemo, useRef, useState } from "react";
import { useMutation, useQueries, useQuery, useQueryClient } from "@tanstack/react-query";
import {
  createTaskRelationship,
  deleteTaskRelationship,
  getTask,
  listTaskRelationships,
  listTasks,
  Task,
  TaskRelationship,
} from "@/lib/api";
import { Badge } from "@/components/ui/Badge";
import { Button } from "@/components/ui/Button";
import { Input } from "@/components/ui/Input";
import { Select } from "@/components/ui/Select";
import { useToast } from "@/components/feedback/Toast";
import { useSearchInput } from "@/lib/useSearchInput";
import { linkLabel } from "./taskLinkLabels";

type AddMode = "blocked_by" | "blocks" | "duplicates" | "relates_to" | "clones" | "caused_by";

const MODE_TYPE: Record<AddMode, string> = {
  blocked_by: "depends_on",
  blocks: "blocks",
  duplicates: "duplicates",
  relates_to: "related_to",
  clones: "clones",
  caused_by: "caused_by",
};
const MODE_LABEL: Record<AddMode, string> = {
  blocked_by: "Blocked by",
  blocks: "Blocks",
  duplicates: "Duplicates",
  relates_to: "Relates to",
  clones: "Clones",
  caused_by: "Caused by",
};
const MODE_HINT: Record<AddMode, string> = {
  blocked_by: "blocks this",
  blocks: "blocked by this",
  duplicates: "duplicated by this",
  relates_to: "relates to this",
  clones: "cloned from this",
  caused_by: "causes this",
};

function otherEnd(rel: TaskRelationship, taskId: string): string {
  return rel.from_task_id === taskId ? rel.to_task_id : rel.from_task_id;
}

function isBlockedBy(rel: TaskRelationship, taskId: string): boolean {
  return (
    (rel.type_key === "blocks" && rel.to_task_id === taskId) ||
    (rel.type_key === "depends_on" && rel.from_task_id === taskId)
  );
}

function isBlocking(rel: TaskRelationship, taskId: string): boolean {
  return (
    (rel.type_key === "blocks" && rel.from_task_id === taskId) ||
    (rel.type_key === "depends_on" && rel.to_task_id === taskId)
  );
}

function DependencySection({
  title,
  relationships,
  taskId,
  titleFor,
  onRemove,
  removing,
  labelFor,
}: {
  title: string;
  relationships: TaskRelationship[];
  taskId: string;
  titleFor: (taskId: string) => string;
  onRemove: (relationshipId: string) => void;
  removing: boolean;
  labelFor?: (relationship: TaskRelationship) => string;
}) {
  return (
    <div>
      <p className="mb-1 text-[10px] uppercase tracking-wide text-slate-500">{title}</p>
      {relationships.length === 0 ? (
        <p className="text-xs text-slate-500">None</p>
      ) : (
        <ul className="divide-y divide-slate-800 rounded-md border border-slate-800">
          {relationships.map((rel) => {
            const other = otherEnd(rel, taskId);
            return (
              <li key={rel.id} className="flex items-center gap-2 px-2 py-1.5 text-xs">
                <span className="min-w-0 flex-1 truncate text-slate-300">{titleFor(other)}</span>
                <Badge variant="slate">{labelFor ? labelFor(rel) : rel.type_key}</Badge>
                <button
                  type="button"
                  aria-label={`Remove dependency ${titleFor(other)}`}
                  disabled={removing}
                  onClick={() => onRemove(rel.id)}
                  className="rounded px-1 text-slate-500 hover:bg-slate-800 hover:text-slate-200 disabled:opacity-40"
                >
                  ×
                </button>
              </li>
            );
          })}
        </ul>
      )}
    </div>
  );
}

/** Dependency editor for a task, backed by the task relationship API. */
export function TaskDependencies({ task }: { task: Task }) {
  const queryClient = useQueryClient();
  const toast = useToast();
  const [mode, setMode] = useState<AddMode>("blocked_by");
  const [search, setSearch] = useState("");
  const searchInput = useSearchInput(search, setSearch);
  const searchText = searchInput.text.trim();
  const searchRef = useRef<HTMLInputElement>(null);

  const relsQuery = useQuery({
    queryKey: ["task-relationships", task.id],
    queryFn: ({ signal }) => listTaskRelationships(task.id, signal),
  });
  const relationships = relsQuery.data ?? [];
  const dependencyRelationships = useMemo(
    () => relationships.filter((rel) => isBlockedBy(rel, task.id) || isBlocking(rel, task.id)),
    [relationships, task.id],
  );
  const blockedBy = useMemo(
    () => dependencyRelationships.filter((rel) => isBlockedBy(rel, task.id)),
    [dependencyRelationships, task.id],
  );
  const namedRelationships = useMemo(
    () => relationships.filter((rel) => !isBlockedBy(rel, task.id) && !isBlocking(rel, task.id)),
    [relationships, task.id],
  );
  const blocking = useMemo(
    () => dependencyRelationships.filter((rel) => isBlocking(rel, task.id)),
    [dependencyRelationships, task.id],
  );

  const relatedIds = useMemo(
    () => Array.from(new Set(relationships.map((rel) => otherEnd(rel, task.id)).filter(Boolean))),
    [relationships, task.id],
  );
  const relatedQueries = useQueries({
    queries: relatedIds.map((taskId) => ({
      queryKey: ["task", taskId],
      queryFn: ({ signal }: { signal: AbortSignal }) => getTask(taskId, signal),
    })),
  });
  const titleFor = (taskId: string): string => {
    if (!taskId) return "Hidden card";
    const index = relatedIds.indexOf(taskId);
    const related = index >= 0 ? relatedQueries[index]?.data : undefined;
    return related ? `#${related.number} ${related.title}` : relatedQueries[index]?.isPending ? "Loading…" : "Hidden card";
  };

  const candidateQuery = useQuery({
    queryKey: ["tasks", "dependency-search", task.workspace_id, search.trim()],
    queryFn: ({ signal }) =>
      listTasks({ workspace_id: task.workspace_id, q: search.trim(), limit: 10 }, signal),
    enabled: search.trim().length >= 2,
    placeholderData: (previous, previousQuery) =>
      previousQuery?.queryKey[2] === task.workspace_id ? previous : undefined,
  });
  const existingIds = useMemo(
    () => new Set([task.id, ...relationships.map((rel) => otherEnd(rel, task.id))]),
    [relationships, task.id],
  );
  // Matches on screen belong to an earlier term until this one is answered.
  const updating = searchText !== search.trim() || candidateQuery.isPlaceholderData;
  const candidates = (candidateQuery.data ?? []).filter((candidate) => !existingIds.has(candidate.id));

  const refresh = () => {
    void queryClient.invalidateQueries({ queryKey: ["task-relationships", task.id] });
    void queryClient.invalidateQueries({ queryKey: ["task", task.id] });
    // Links do not change which cards match a term, so spare the open search.
    void queryClient.invalidateQueries({
      queryKey: ["tasks"],
      predicate: (query) => query.queryKey[1] !== "dependency-search",
    });
    void queryClient.invalidateQueries({ queryKey: ["board-snapshot"] });
  };

  const add = useMutation({
    mutationFn: ({ toTaskId, typeKey }: { toTaskId: string; typeKey: string }) =>
      createTaskRelationship(task.id, { to_task_id: toTaskId, type_key: typeKey }),
    onSuccess: () => {
      setSearch("");
      searchInput.setText("");
      refresh();
      // The match that was chosen is gone; keep the keyboard next to it.
      searchRef.current?.focus();
      toast({ variant: "success", title: "Dependency added" });
    },
    onError: (error: Error) => toast({ variant: "error", title: "Could not add the dependency", description: error.message }),
  });
  const remove = useMutation({
    mutationFn: deleteTaskRelationship,
    onSuccess: refresh,
    onError: (error: Error) => toast({ variant: "error", title: "Could not remove the dependency", description: error.message }),
  });
  const clear = useMutation({
    mutationFn: async () => {
      for (const rel of dependencyRelationships) await deleteTaskRelationship(rel.id);
    },
    onSuccess: () => {
      refresh();
      toast({ variant: "success", title: "Dependencies cleared" });
    },
    onError: (error: Error) => toast({ variant: "error", title: "Could not clear the dependencies", description: error.message }),
  });

  return (
    <div className="space-y-3 rounded-md border border-slate-800 p-3">
      <div className="flex items-center gap-2">
        <p className="text-[10px] font-bold uppercase tracking-label text-slate-500">Dependencies</p>
        {task.blocked ? <Badge variant="amber">blocked</Badge> : null}
        <Button
          size="sm"
          variant="ghost"
          className="ml-auto"
          disabled={dependencyRelationships.length === 0 || clear.isPending}
          onClick={() => clear.mutate()}
        >
          Clear
        </Button>
      </div>

      <DependencySection
        title="Blocked by"
        relationships={blockedBy}
        taskId={task.id}
        titleFor={titleFor}
        onRemove={(relationshipId) => remove.mutate(relationshipId)}
        removing={remove.isPending}
      />
      <DependencySection
        title="Blocks"
        relationships={blocking}
        taskId={task.id}
        titleFor={titleFor}
        onRemove={(relationshipId) => remove.mutate(relationshipId)}
        removing={remove.isPending}
      />
      <DependencySection
        title="Named links"
        relationships={namedRelationships}
        taskId={task.id}
        titleFor={titleFor}
        onRemove={(relationshipId) => remove.mutate(relationshipId)}
        removing={remove.isPending}
        labelFor={(rel) => linkLabel(rel.type_key, rel.from_task_id === task.id ? "forward" : "inverse")}
      />

      <div className="flex flex-wrap items-center gap-2">
        <Select
          aria-label="Dependency direction"
          value={mode}
          onChange={(event) => setMode(event.target.value as AddMode)}
          className="w-36"
        >
          {(Object.keys(MODE_LABEL) as AddMode[]).map((value) => (
            <option key={value} value={value}>
              {MODE_LABEL[value]}
            </option>
          ))}
        </Select>
        <Input
          ref={searchRef}
          value={searchInput.text}
          onChange={(event) => searchInput.setText(event.target.value)}
          onKeyDown={searchInput.onKeyDown}
          placeholder="Search tasks to link…"
          aria-label="Search tasks to link"
          className="min-w-0 flex-1"
        />
      </div>
      {searchText.length >= 2 ? (
        <div className="space-y-1" aria-busy={updating || candidateQuery.isLoading}>
          {updating || candidateQuery.isLoading ? (
            <p role="status" className="text-xs text-slate-500">
              {candidates.length > 0 ? "Updating…" : "Searching…"}
            </p>
          ) : candidates.length === 0 ? (
            <p className="text-xs text-slate-500">No matching tasks.</p>
          ) : null}
          {candidates.map((candidate) => (
            <button
              key={candidate.id}
              type="button"
              disabled={add.isPending}
              onClick={() =>
                add.mutate({
                  toTaskId: candidate.id,
                  typeKey: MODE_TYPE[mode],
                })
              }
              className="flex w-full items-center gap-2 rounded border border-slate-800 px-2 py-1.5 text-left text-xs text-slate-300 hover:border-slate-600 hover:bg-slate-800/50 disabled:opacity-50"
            >
              <span className="text-slate-500">#{candidate.number}</span>
              <span className="min-w-0 flex-1 truncate">{candidate.title}</span>
              <span className="text-[10px] uppercase text-indigo-300">
                {MODE_HINT[mode]}
              </span>
            </button>
          ))}
        </div>
      ) : null}
    </div>
  );
}
