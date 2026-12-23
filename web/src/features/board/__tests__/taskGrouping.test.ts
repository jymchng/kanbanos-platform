import { describe, expect, it } from "vitest";
import type { Task } from "@/lib/api";
import { groupTasks } from "../taskGrouping";

const task = (number: number, overrides: Partial<Task> = {}): Task =>
  ({ id: `t${number}`, number, title: `Task ${number}`, ...overrides }) as Task;

describe("groupTasks", () => {
  it("returns one group when grouping is off", () => {
    const tasks = [task(1), task(2)];
    expect(groupTasks(tasks, "none")).toEqual([{ key: "all", label: "", tasks }]);
  });

  it("groups by component, duplicating multi-component cards", () => {
    const groups = groupTasks(
      [task(1, { component_ids: ["a", "b"] }), task(2, { component_ids: ["a"] }), task(3)],
      "component",
      new Map([["a", "API"], ["b", "Web"]]),
    );
    expect(groups.map((group) => group.label)).toEqual(["API", "Web", "No component"]);
    expect(groups[0].tasks.map((entry) => entry.number)).toEqual([1, 2]);
    expect(groups[1].tasks.map((entry) => entry.number)).toEqual([1]);
    expect(groups[2].tasks.map((entry) => entry.number)).toEqual([3]);
  });

  it("groups by fix version and falls back to a short id", () => {
    const groups = groupTasks([task(1, { fix_version_ids: ["12345678-0000-4000-8000-000000000001"] })], "fix_version");
    expect(groups[0].label).toBe("12345678");
  });
});
