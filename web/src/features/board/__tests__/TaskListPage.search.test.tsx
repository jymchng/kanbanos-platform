import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act, fireEvent, render, screen } from "@testing-library/react";
import { createMemoryRouter, RouterProvider } from "react-router-dom";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

vi.mock("@/features/task/TaskDrawer", () => ({ default: () => null }));
vi.mock("@/lib/api", async (importOriginal) => {
  const empty = async () => [];
  return {
    ...(await importOriginal<typeof import("@/lib/api")>()),
    listTasks: vi.fn(),
    listTaskTypes: vi.fn(empty),
    listComponents: vi.fn(empty),
    listReleaseVersions: vi.fn(empty),
    listIdentities: vi.fn(empty),
    listBoards: vi.fn(empty),
    listMilestones: vi.fn(empty),
    listSavedSearches: vi.fn(async () => ({ items: [{ id: "s1", name: "Mine", query: "release", owner_id: "u1" }] })),
  };
});

import { listTasks } from "@/lib/api";
import TaskListPage from "../TaskListPage";

interface Request {
  q?: string;
  workspace?: string;
  signal: AbortSignal;
  answer: (...titles: string[]) => Promise<void>;
}
let requests: Request[] = [];

const tick = (ms = 0) => act(async () => void (await vi.advanceTimersByTimeAsync(ms)));

async function openPage(path = "/workspaces/w1/tasks") {
  const router = createMemoryRouter(
    [
      { path: "/workspaces/:workspaceId/tasks", element: <TaskListPage /> },
      { path: "/start", element: <p>Start</p> },
    ],
    { initialEntries: ["/start"] },
  );
  render(
    <QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}>
      <RouterProvider router={router} />
    </QueryClientProvider>,
  );
  await act(async () => void (await router.navigate(path)));
  await tick();
  return router;
}

const box = () => screen.getByLabelText("Search tasks") as HTMLInputElement;

async function type(text: string, gapMs = 80) {
  for (const char of text) {
    fireEvent.change(box(), { target: { value: box().value + char } });
    await tick(gapMs);
  }
}

describe("task list search", () => {
  beforeEach(() => {
    vi.useFakeTimers();
    requests = [];
    vi.mocked(listTasks).mockImplementation(
      (params, signal) =>
        new Promise((resolve) => {
          requests.push({
            q: params?.q,
            workspace: params?.workspace_id,
            signal: signal!,
            answer: async (...titles) => {
              const items = titles.map((title, i) => ({ id: title, number: i + 1, title, type_key: "task", state_key: "ready" }));
              resolve(Object.assign(items, { items, total: items.length, limit: 100, offset: 0 }) as never);
              await tick();
            },
          });
        }),
    );
  });
  afterEach(() => {
    vi.useRealTimers();
  });

  it("sends one request for a typed word", async () => {
    await openPage();
    await requests[0].answer("Card A");
    requests = [];
    await type("release");
    expect(box().value).toBe("release");
    await tick(1000);
    expect(requests.map((r) => r.q)).toEqual(["release"]);
  });

  it("searches at once on Enter, and only once", async () => {
    await openPage();
    await requests[0].answer("Card A");
    await type("bug", 0);
    fireEvent.keyDown(box(), { key: "Enter" });
    await tick();
    expect(requests.map((r) => r.q)).toEqual([undefined, "bug"]);
    await tick(1000);
    expect(requests).toHaveLength(2);
  });

  it("aborts a superseded search and ignores its late answer", async () => {
    await openPage();
    await requests[0].answer("Card A");
    await type("a");
    await tick(1000);
    await type("b");
    await tick(1000);
    const [, first, second] = requests;
    expect([first.q, second.q]).toEqual(["a", "ab"]);
    expect(first.signal.aborted).toBe(true);
    await second.answer("Newer");
    await first.answer("Older");
    expect(screen.getByText("Newer")).toBeTruthy();
    expect(screen.queryByText("Older")).toBeNull();
  });

  it("keeps the previous rows, marked as updating, while it searches", async () => {
    await openPage();
    await requests[0].answer("Card A");
    expect(screen.getByRole("table").getAttribute("aria-busy")).toBe("false");
    await type("x");
    await tick(1000);
    expect(screen.getByText("Card A")).toBeTruthy();
    expect(screen.getByRole("table").getAttribute("aria-busy")).toBe("true");
    expect(screen.getByText("Updating…").getAttribute("role")).toBe("status");
    await requests[1].answer("Card X");
    expect(screen.queryByText("Card A")).toBeNull();
    expect(screen.queryByText("Updating…")).toBeNull();
  });

  it("never shows another workspace's rows as the previous ones", async () => {
    const router = await openPage();
    await requests[0].answer("Card A");
    await act(async () => void (await router.navigate("/workspaces/w2/tasks")));
    await tick();
    expect(requests[1].workspace).toBe("w2");
    expect(screen.queryByText("Card A")).toBeNull();
  });

  it("restores the search from the URL and leaves the page with one Back", async () => {
    const router = await openPage("/workspaces/w1/tasks?q=release&state=ready");
    expect(box().value).toBe("release");
    expect(requests.map((r) => r.q)).toEqual(["release"]);
    await type(" two");
    await tick(1000);
    const query = new URLSearchParams(router.state.location.search);
    expect([query.get("q"), query.get("state")]).toEqual(["release two", "ready"]);
    await act(async () => void (await router.navigate(-1)));
    expect(screen.getByText("Start")).toBeTruthy();
  });

  it("follows the URL when it changes from outside", async () => {
    const router = await openPage("/workspaces/w1/tasks?q=one");
    await act(async () => void (await router.navigate("/workspaces/w1/tasks?q=two")));
    await tick();
    expect(box().value).toBe("two");
    await act(async () => void (await router.navigate(-1)));
    await tick(1000);
    expect(box().value).toBe("one");
  });

  it("lets a saved search replace text that is still waiting", async () => {
    const router = await openPage();
    await requests[0].answer("Card A");
    await type("zzz", 0);
    fireEvent.change(screen.getByLabelText("Saved searches"), { target: { value: "s1" } });
    await tick(1000);
    expect(box().value).toBe("release");
    expect(requests.map((r) => r.q)).toEqual([undefined, "release"]);
    expect(new URLSearchParams(router.state.location.search).get("saved")).toBe("s1");
  });
});
