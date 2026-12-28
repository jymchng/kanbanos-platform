import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act, fireEvent, render, screen } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { ToastProvider } from "@/components/feedback/Toast";
import type { Task } from "@/lib/api";

vi.mock("@/lib/api", async (importOriginal) => ({
  ...(await importOriginal<typeof import("@/lib/api")>()),
  listTasks: vi.fn(),
  listTaskRelationships: vi.fn(async () => []),
  createTaskRelationship: vi.fn(async () => ({})),
}));

import { createTaskRelationship, listTaskRelationships, listTasks } from "@/lib/api";
import { TaskDependencies } from "../TaskDependencies";

const task = { id: "task-1", workspace_id: "w1", number: 1, title: "This card" } as Task;
let requests: { q?: string; signal: AbortSignal; answer: (...titles: string[]) => Promise<void> }[] = [];

const tick = (ms = 0) => act(async () => void (await vi.advanceTimersByTimeAsync(ms)));
const box = () => screen.getByLabelText("Search tasks to link") as HTMLInputElement;

async function type(text: string, gapMs = 80) {
  for (const char of text) {
    fireEvent.change(box(), { target: { value: box().value + char } });
    await tick(gapMs);
  }
}

describe("dependency picker search", () => {
  beforeEach(async () => {
    vi.useFakeTimers();
    vi.clearAllMocks();
    requests = [];
    vi.mocked(listTasks).mockImplementation(
      (params, signal) =>
        new Promise((resolve) => {
          requests.push({
            q: params?.q,
            signal: signal!,
            answer: async (...titles) => {
              const items = titles.map((title, i) => ({ id: title, number: i + 2, title }));
              resolve(Object.assign(items, { items, total: items.length, limit: 10, offset: 0 }) as never);
              await tick();
            },
          });
        }),
    );
    render(
      <QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}>
        <ToastProvider>
          <TaskDependencies task={task} />
        </ToastProvider>
      </QueryClientProvider>,
    );
    await tick();
  });
  afterEach(() => {
    vi.useRealTimers();
  });

  it("sends one request for a typed word", async () => {
    await type("release");
    expect(box().value).toBe("release");
    await tick(1000);
    expect(requests.map((r) => r.q)).toEqual(["release"]);
  });

  it("returns focus to the search field after a link is added", async () => {
    await type("bug", 0);
    fireEvent.keyDown(box(), { key: "Enter" });
    await tick();
    await requests[0].answer("First match");
    const match = screen.getByRole("button", { name: /First match/ });
    match.focus();
    fireEvent.click(match);
    await tick();
    expect(screen.queryByRole("button", { name: /First match/ })).toBeNull();
    expect(document.activeElement).toBe(box());
  });

  it("searches at once on Enter", async () => {
    await type("bug", 0);
    fireEvent.keyDown(box(), { key: "Enter" });
    await tick();
    expect(requests.map((r) => r.q)).toEqual(["bug"]);
  });

  it("says it is searching, not that nothing matches, before the request goes out", async () => {
    await type("bug", 0);
    expect(screen.getByText("Searching…")).toBeTruthy();
    expect(screen.queryByText("No matching tasks.")).toBeNull();
  });

  it("keeps previous matches while updating, and drops a superseded answer", async () => {
    await type("aa");
    await tick(1000);
    await requests[0].answer("First match");
    await type("b");
    await tick(1000);
    expect(screen.getByText("First match")).toBeTruthy();
    expect(screen.getByText("Updating…").getAttribute("role")).toBe("status");
    await type("c");
    await tick(1000);
    expect(requests[1].signal.aborted).toBe(true);
    await requests[2].answer("Newer");
    await requests[1].answer("Older");
    expect(screen.getByText("Newer")).toBeTruthy();
    expect(screen.queryByText("Older")).toBeNull();
    expect(screen.queryByText("Updating…")).toBeNull();
  });

  it("clears the box after linking without another search", async () => {
    await type("aa");
    await tick(1000);
    await requests[0].answer("First match");
    fireEvent.click(screen.getByText("First match"));
    await tick(1000);
    expect(createTaskRelationship).toHaveBeenCalledTimes(1);
    expect(box().value).toBe("");
    expect(screen.queryByText("First match")).toBeNull();
    expect(requests).toHaveLength(1);
  });
});

it("shows a link to a card that may not be read, without asking for that card", async () => {
  vi.mocked(listTaskRelationships).mockResolvedValue([
    { id: "r1", tenant_id: "t1", from_task_id: "", to_task_id: "task-1", type_key: "blocks", hidden: true, created_by: "u", created_at: "" },
  ]);
  const fetched = vi.fn();
  vi.stubGlobal("fetch", fetched);
  render(
    <QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}>
      <ToastProvider>
        <TaskDependencies task={task} />
      </ToastProvider>
    </QueryClientProvider>,
  );
  expect(await screen.findByText("Hidden card")).toBeTruthy();
  expect(fetched).not.toHaveBeenCalled();
  vi.unstubAllGlobals();
});
