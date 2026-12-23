import { useEffect, useState } from "react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import {
  listComponents,
  listReleaseVersions,
  setTaskClassification,
  Task,
} from "@/lib/api";
import { Button } from "@/components/ui/Button";

export interface TaskClassificationProps {
  task: Task;
}

function CheckGroup({
  label,
  options,
  selected,
  onToggle,
}: {
  label: string;
  options: { id: string; name: string }[];
  selected: Set<string>;
  onToggle: (id: string) => void;
}) {
  return (
    <fieldset>
      <legend className="mb-1 font-mono text-[10px] font-bold uppercase tracking-label text-slate-500">{label}</legend>
      {options.length === 0 ? (
        <p className="text-xs text-slate-500">None configured.</p>
      ) : (
        <div className="flex flex-wrap gap-x-3 gap-y-1">
          {options.map((option) => (
            <label key={option.id} className="flex items-center gap-1 text-xs text-slate-300">
              <input
                type="checkbox"
                checked={selected.has(option.id)}
                onChange={() => onToggle(option.id)}
                className="h-3 w-3 rounded border-slate-600 bg-slate-900 text-indigo-500"
              />
              {option.name}
            </label>
          ))}
        </div>
      )}
    </fieldset>
  );
}

/** Multi-select components / affects / fix versions for one card. */
export function TaskClassification({ task }: TaskClassificationProps) {
  const queryClient = useQueryClient();
  const [components, setComponents] = useState(() => new Set(task.component_ids ?? []));
  const [affects, setAffects] = useState(() => new Set(task.affects_version_ids ?? []));
  const [fixes, setFixes] = useState(() => new Set(task.fix_version_ids ?? []));
  const [error, setError] = useState<string | null>(null);

  useEffect(() => {
    setComponents(new Set(task.component_ids ?? []));
    setAffects(new Set(task.affects_version_ids ?? []));
    setFixes(new Set(task.fix_version_ids ?? []));
  }, [task.id, task.component_ids, task.affects_version_ids, task.fix_version_ids]);

  const componentsQuery = useQuery({
    queryKey: ["components", task.workspace_id],
    queryFn: ({ signal }) => listComponents(task.workspace_id, signal),
  });
  const versionsQuery = useQuery({
    queryKey: ["release-versions", task.workspace_id],
    queryFn: ({ signal }) => listReleaseVersions(task.workspace_id, signal),
  });
  const save = useMutation({
    mutationFn: () =>
      setTaskClassification(task.id, {
        component_ids: [...components],
        affects_version_ids: [...affects],
        fix_version_ids: [...fixes],
      }),
    onSuccess: (updated) => {
      setError(null);
      queryClient.setQueryData(["task", task.id], updated);
      void queryClient.invalidateQueries({ queryKey: ["tasks"] });
      void queryClient.invalidateQueries({ queryKey: ["board-snapshot"] });
    },
    onError: (e: unknown) => setError(e instanceof Error ? e.message : "Could not save classification"),
  });

  const toggle = (setter: typeof setComponents) => (id: string) =>
    setter((current) => {
      const next = new Set(current);
      if (next.has(id)) next.delete(id);
      else next.add(id);
      return next;
    });

  const componentOptions = (componentsQuery.data ?? []).map((component) => ({ id: component.id, name: `${component.name} (${component.key})` }));
  const versionOptions = (versionsQuery.data ?? []).map((version) => ({
    id: version.id,
    name: `${version.name}${version.released ? " · released" : ""}`,
  }));

  return (
    <div className="space-y-2">
      <CheckGroup label="Components" options={componentOptions} selected={components} onToggle={toggle(setComponents)} />
      <CheckGroup label="Affects versions" options={versionOptions} selected={affects} onToggle={toggle(setAffects)} />
      <CheckGroup label="Fix versions" options={versionOptions} selected={fixes} onToggle={toggle(setFixes)} />
      <div className="flex items-center gap-2">
        <Button size="sm" disabled={save.isPending} onClick={() => save.mutate()}>
          {save.isPending ? "Saving…" : "Save classification"}
        </Button>
        {error ? <span role="alert" className="text-xs text-red-300">{error}</span> : null}
      </div>
    </div>
  );
}
