import { beforeEach, describe, expect, it } from "vitest";
import {
  RECENT_TASKS_LIMIT,
  RecentTask,
  readRecentTasks,
  recordRecentTask,
} from "./recentTasks";

const task = (number: number, title = `Task ${number}`): RecentTask => ({
  id: `task-${number}`,
  number,
  title,
  stateKey: "todo",
});

beforeEach(() => {
  window.localStorage.clear();
});

describe("recordRecentTask", () => {
  it("orders entries newest first", () => {
    recordRecentTask("w1", task(1));
    recordRecentTask("w1", task(2));
    recordRecentTask("w1", task(3));

    expect(readRecentTasks("w1").map((entry) => entry.number)).toEqual([3, 2, 1]);
  });

  it("dedupes by id and moves a reopened task to the front", () => {
    recordRecentTask("w1", task(1));
    recordRecentTask("w1", task(2));
    recordRecentTask("w1", task(1, "Task 1 renamed"));

    const entries = readRecentTasks("w1");
    expect(entries).toHaveLength(2);
    expect(entries.map((entry) => entry.number)).toEqual([1, 2]);
    expect(entries[0].title).toBe("Task 1 renamed");
  });

  it("caps the list at the limit, dropping the oldest entries", () => {
    for (let number = 1; number <= RECENT_TASKS_LIMIT + 5; number += 1) {
      recordRecentTask("w1", task(number));
    }

    const entries = readRecentTasks("w1");
    expect(entries).toHaveLength(RECENT_TASKS_LIMIT);
    expect(entries[0].number).toBe(RECENT_TASKS_LIMIT + 5);
    expect(entries[entries.length - 1].number).toBe(6);
  });

  it("keeps each workspace separate", () => {
    recordRecentTask("w1", task(1));
    recordRecentTask("w2", task(2));

    expect(readRecentTasks("w1").map((entry) => entry.number)).toEqual([1]);
    expect(readRecentTasks("w2").map((entry) => entry.number)).toEqual([2]);
  });

  it("ignores corrupt storage instead of throwing", () => {
    window.localStorage.setItem("kanbanos_recent_tasks:w1", "{not json");
    expect(readRecentTasks("w1")).toEqual([]);

    const valid = { id: "ok", number: 1, title: "Keep", stateKey: "todo" };
    window.localStorage.setItem(
      "kanbanos_recent_tasks:w1",
      JSON.stringify([
        valid,
        { ...valid, id: "bad-number", number: "2" },
        { ...valid, id: "zero", number: 0 },
        { ...valid, id: "bad-title", title: "" },
        { ...valid, id: "bad-state", stateKey: "" },
      ]),
    );
    expect(readRecentTasks("w1")).toEqual([valid]);
  });
});
