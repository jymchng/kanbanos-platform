import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { beforeEach, describe, expect, it, vi } from "vitest";
import type { Task, TaskComment } from "@/lib/api";
import { ToastProvider } from "@/components/feedback/Toast";
import TaskDrawer from "./TaskDrawer";

vi.mock("@/lib/api", async (importOriginal) => {
  const actual = await importOriginal<typeof import("@/lib/api")>();
  return {
    ...actual,
    getTask: vi.fn(),
    getTaskTransitions: vi.fn(),
    listIdentities: vi.fn(),
    listTaskComments: vi.fn(),
    listTaskHistory: vi.fn(),
    api: { get: vi.fn() },
  };
});

import {
  api,
  getTask,
  getTaskTransitions,
  listIdentities,
  listTaskComments,
  listTaskHistory,
} from "@/lib/api";

const task: Task = {
  id: "task-1",
  tenant_id: "t1",
  workspace_id: "w1",
  number: 57,
  type_key: "task",
  title: "Drawer performance",
  workflow_key: "software_dev",
  state_key: "ready",
  version: 1,
  created_at: "2026-01-01T00:00:00Z",
  updated_at: "2026-01-01T00:00:00Z",
};

const comment: TaskComment = {
  id: "c1",
  tenant_id: "t1",
  task_id: "task-1",
  parent_id: null,
  author_id: "u1",
  author_type: "human",
  body: "First comment",
  created_at: "2026-01-01T00:00:00Z",
  updated_at: "2026-01-01T00:00:00Z",
};

function renderDrawer() {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  const view = render(
    <QueryClientProvider client={client}>
      <ToastProvider>
        <TaskDrawer taskId="task-1" onClose={() => {}} />
      </ToastProvider>
    </QueryClientProvider>,
  );
  return { ...view, client };
}

describe("TaskDrawer data loading", () => {
  beforeEach(() => {
    vi.clearAllMocks();
    vi.mocked(getTask).mockResolvedValue(task);
    vi.mocked(getTaskTransitions).mockResolvedValue([]);
    vi.mocked(listIdentities).mockResolvedValue([] as never);
    vi.mocked(api.get).mockRejectedValue(new Error("not found"));
    vi.mocked(listTaskComments).mockResolvedValue({
      items: [comment],
      nextCursor: null,
      hasMore: false,
      limit: 20,
    });
    vi.mocked(listTaskHistory).mockResolvedValue({ items: [], nextCursor: null, hasMore: false, limit: 30 });
  });

  it("keeps the thread and timeline lazy until their tabs open", async () => {
    const user = userEvent.setup();
    renderDrawer();

    await waitFor(() => expect(getTask).toHaveBeenCalledTimes(1));
    expect(listTaskComments).not.toHaveBeenCalled();
    expect(listTaskHistory).not.toHaveBeenCalled();

    await user.click(await screen.findByRole("tab", { name: "Thread" }));
    await waitFor(() => expect(listTaskComments).toHaveBeenCalledTimes(1));
    expect(vi.mocked(listTaskComments).mock.calls[0][1]).toMatchObject({ limit: 20, cursor: null });
    expect(listTaskHistory).not.toHaveBeenCalled();
    expect(await screen.findByText("First comment")).toBeTruthy();

    await user.click(screen.getByRole("tab", { name: /Activity/ }));
    await waitFor(() => expect(listTaskHistory).toHaveBeenCalledTimes(1));
    expect(vi.mocked(listTaskHistory).mock.calls[0][1]).toMatchObject({ limit: 30, cursor: null });
    // The thread page is reused from the cache instead of being fetched again.
    expect(listTaskComments).toHaveBeenCalledTimes(1);
  });

  it("does not refetch the thread or timeline on unrelated board events", async () => {
    const user = userEvent.setup();
    const { client } = renderDrawer();

    await user.click(await screen.findByRole("tab", { name: "Thread" }));
    await waitFor(() => expect(listTaskComments).toHaveBeenCalledTimes(1));

    // BoardPage invalidates only the board snapshot on task/board websocket
    // events; the drawer's paginated caches must stay untouched.
    await client.invalidateQueries({ queryKey: ["board-snapshot"] });
    await client.invalidateQueries({ queryKey: ["tasks"] });

    expect(listTaskComments).toHaveBeenCalledTimes(1);
    expect(listTaskHistory).not.toHaveBeenCalled();
  });
});
