import type { Task } from "@/lib/api";

export type TaskGroupBy = "none" | "component" | "fix_version";

export const TASK_GROUP_OPTIONS: { value: TaskGroupBy; label: string }[] = [
  { value: "none", label: "No grouping" },
  { value: "component", label: "Group by component" },
  { value: "fix_version", label: "Group by fix version" },
];

export interface TaskGroup {
  key: string;
  label: string;
  tasks: Task[];
}

/**
 * Groups a task page by component or fix version. A card with several ids
 * appears in each matching group; cards with none land in an explicit bucket.
 */
export function groupTasks(
  tasks: Task[],
  groupBy: TaskGroupBy,
  componentNames: ReadonlyMap<string, string> = new Map(),
  versionNames: ReadonlyMap<string, string> = new Map(),
): TaskGroup[] {
  if (groupBy === "none") return [{ key: "all", label: "", tasks }];
  const buckets = new Map<string, Task[]>();
  const add = (key: string, task: Task) => {
    const bucket = buckets.get(key) ?? [];
    bucket.push(task);
    buckets.set(key, bucket);
  };
  for (const task of tasks) {
    const ids = groupBy === "component" ? task.component_ids ?? [] : task.fix_version_ids ?? [];
    if (ids.length === 0) add("", task);
    else for (const id of ids) add(id, task);
  }
  const label = (key: string) => {
    if (key === "") return groupBy === "component" ? "No component" : "No fix version";
    const name = groupBy === "component" ? componentNames.get(key) : versionNames.get(key);
    return name ?? key.slice(0, 8);
  };
  return Array.from(buckets.entries())
    .map(([key, group]) => ({ key, label: label(key), tasks: group }))
    .sort((a, b) => (a.key === "" ? 1 : b.key === "" ? -1 : a.label.localeCompare(b.label)));
}
