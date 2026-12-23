import { describe, expect, it } from "vitest";
import { drawerTaskFromParams, withDrawerTask } from "../boardTaskParam";

describe("board task drawer URL state", () => {
  it("sets the task and keeps the other board params", () => {
    const params = new URLSearchParams("presentation=calendar&view=v1");
    const next = withDrawerTask(params, "task-1");
    expect(next.get("task")).toBe("task-1");
    expect(next.get("presentation")).toBe("calendar");
    expect(next.get("view")).toBe("v1");
    expect(drawerTaskFromParams(next)).toBe("task-1");
  });

  it("removes only the task when the drawer closes", () => {
    const params = new URLSearchParams("task=task-1&presentation=list");
    const next = withDrawerTask(params, null);
    expect(next.get("task")).toBeNull();
    expect(next.get("presentation")).toBe("list");
    expect(drawerTaskFromParams(next)).toBeNull();
  });

  it("does not mutate the input params", () => {
    const params = new URLSearchParams("task=task-1");
    withDrawerTask(params, "task-2");
    expect(params.get("task")).toBe("task-1");
  });
});
