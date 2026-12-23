import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { fireEvent, render, screen, waitFor } from "@testing-library/react";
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
    listIdentitiesByIds: vi.fn(),
    listTaskComments: vi.fn(),
    listTaskHistory: vi.fn(),
    listTaskReviews: vi.fn(),
    listTaskHandoffs: vi.fn(),
    createTaskHandoff: vi.fn(),
    updateTask: vi.fn(),
    listTasks: vi.fn(),
    transitionTask: vi.fn(),
    api: { get: vi.fn() },
  };
});

import {
  ApiError,
  api,
  getTask,
  getTaskTransitions,
  listIdentitiesByIds,
  listTaskComments,
  listTaskHandoffs,
  listTaskHistory,
  listTaskReviews,
  listTasks,
  transitionTask,
  updateTask,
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

function renderDrawer(onClose: () => void = vi.fn()) {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  const view = render(
    <QueryClientProvider client={client}>
      <ToastProvider>
        <TaskDrawer taskId="task-1" onClose={onClose} />
      </ToastProvider>
    </QueryClientProvider>,
  );
  return { ...view, client, onClose };
}

describe("TaskDrawer data loading", () => {
  beforeEach(() => {
    vi.clearAllMocks();
    vi.mocked(getTask).mockResolvedValue(task);
    vi.mocked(getTaskTransitions).mockResolvedValue([]);
    vi.mocked(listTasks).mockResolvedValue(Object.assign([], { total: 0, items: [], limit: 5, offset: 0 }) as never);
    vi.mocked(transitionTask).mockResolvedValue(task);
    vi.mocked(listIdentitiesByIds).mockResolvedValue([] as never);
    vi.mocked(listTaskReviews).mockResolvedValue([]);
    vi.mocked(listTaskHandoffs).mockResolvedValue([]);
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
    expect(listTaskHandoffs).not.toHaveBeenCalled();

    await user.click(await screen.findByRole("tab", { name: /Handoffs/ }));
    await waitFor(() => expect(listTaskHandoffs).toHaveBeenCalledTimes(1));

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

  it("sends the version of the previous save on the next edit", async () => {
    const user = userEvent.setup();
    // The server keeps the title and version it last stored.
    let stored = task;
    vi.mocked(getTask).mockImplementation(async () => stored);
    vi.mocked(updateTask).mockImplementation(async (_id, input, version) => {
      stored = { ...stored, ...input, version: version + 1 } as Task;
      return stored;
    });
    renderDrawer();

    await user.click(await screen.findByRole("button", { name: "Drawer performance" }));
    await user.type(screen.getByDisplayValue("Drawer performance"), " one");
    await user.click(screen.getByRole("button", { name: "Save" }));
    await user.click(await screen.findByRole("button", { name: "Drawer performance one" }));
    await user.type(screen.getByDisplayValue("Drawer performance one"), " two");
    await user.click(screen.getByRole("button", { name: "Save" }));

    await waitFor(() => expect(updateTask).toHaveBeenCalledTimes(2));
    expect(vi.mocked(updateTask).mock.calls.map((call) => call[2])).toEqual([1, 2]);
  });

  it("offers reload and re-apply on a version conflict without overwriting", async () => {
    const user = userEvent.setup();
    vi.mocked(updateTask).mockRejectedValueOnce(
      new ApiError("stale", "concurrency_conflict", 409, {
        expected_version: 1,
        current_version: 6,
        actor: { id: "u2", type: "human" },
        timestamp: "2026-01-01T00:00:00Z",
        field_diff: { title: { submitted: "Drawer performance draft", current: "Drawer performance" } },
      }),
    );
    renderDrawer();

    await user.click(await screen.findByRole("button", { name: "Drawer performance" }));
    await user.type(screen.getByDisplayValue("Drawer performance"), " draft");
    vi.mocked(getTask).mockResolvedValue({ ...task, version: 6 });
    await user.click(screen.getByRole("button", { name: "Save" }));

    expect(await screen.findByRole("dialog", { name: /This card changed while you were editing/i })).toBeTruthy();
    // The diff is shown and the draft is kept.
    expect(screen.getByText("title")).toBeTruthy();
    expect(screen.getByDisplayValue("Drawer performance draft")).toBeTruthy();

    await user.click(screen.getByRole("button", { name: "Reload latest" }));
    await waitFor(() =>
      expect(screen.queryByRole("dialog", { name: /This card changed while you were editing/i })).toBeNull(),
    );

    vi.mocked(updateTask).mockResolvedValue({ ...task, title: "Drawer performance draft", version: 7 });
    await user.click(screen.getByRole("button", { name: "Save" }));
    await waitFor(() => expect(updateTask).toHaveBeenCalledTimes(2));
    expect(vi.mocked(updateTask).mock.calls[1][2]).toBe(6);
  });

  it("re-applies the draft on top of the latest version", async () => {
    const user = userEvent.setup();
    vi.mocked(updateTask).mockRejectedValueOnce(new ApiError("stale", "concurrency_conflict", 409, {
      expected_version: 1,
      current_version: 6,
    }));
    renderDrawer();

    await user.click(await screen.findByRole("button", { name: "Drawer performance" }));
    await user.type(screen.getByDisplayValue("Drawer performance"), " draft");
    vi.mocked(getTask).mockResolvedValue({ ...task, version: 6 });
    vi.mocked(updateTask).mockResolvedValueOnce({ ...task, title: "Drawer performance draft", version: 7 });
    await user.click(screen.getByRole("button", { name: "Save" }));

    await user.click(await screen.findByRole("button", { name: "Re-apply my edit" }));

    await waitFor(() => expect(updateTask).toHaveBeenCalledTimes(2));
    expect(vi.mocked(updateTask).mock.calls[1][1]).toMatchObject({ title: "Drawer performance draft" });
    expect(vi.mocked(updateTask).mock.calls[1][2]).toBe(6);
  });

  it("closes on Escape and ignores other keys", () => {
    const { onClose } = renderDrawer();
    fireEvent.keyDown(window, { key: "Enter" });
    expect(onClose).not.toHaveBeenCalled();
    fireEvent.keyDown(window, { key: "Escape" });
    expect(onClose).toHaveBeenCalledTimes(1);
  });

  it("does not close while an input is being edited", async () => {
    const user = userEvent.setup();
    const { onClose } = renderDrawer();
    await user.click(await screen.findByRole("button", { name: "Drawer performance" }));
    const input = screen.getByDisplayValue("Drawer performance");
    fireEvent.keyDown(input, { key: "Escape" });
    expect(onClose).not.toHaveBeenCalled();
  });

  it("does not close while a nested dialog is open", async () => {
    const user = userEvent.setup();
    const { onClose } = renderDrawer();
    await user.click(await screen.findByRole("button", { name: "Cancel card" }));
    expect((await screen.findAllByRole("dialog")).length).toBeGreaterThan(1);
    fireEvent.keyDown(window, { key: "Escape" });
    expect(onClose).not.toHaveBeenCalled();
  });

  it("collects a resolution before a terminal transition", async () => {
    const user = userEvent.setup();
    vi.mocked(getTaskTransitions).mockResolvedValue([
      { key: "finish", from: "ready", to: "done", label: "Finish", to_terminal: true, require_resolution: true },
    ]);
    renderDrawer();

    await user.click(await screen.findByRole("button", { name: "Finish" }));

    const confirm = screen.getByRole("button", { name: "Confirm" }) as HTMLButtonElement;
    expect(confirm.disabled).toBe(true);
    await user.selectOptions(screen.getByLabelText("Resolution"), "duplicate");
    await user.type(screen.getByLabelText("Duplicate of task id"), "task-2");
    expect(confirm.disabled).toBe(false);
    await user.click(confirm);

    await waitFor(() =>
      expect(transitionTask).toHaveBeenCalledWith("task-1", "finish", undefined, undefined, undefined, {
        resolution: "duplicate",
        duplicateOfTaskId: "task-2",
      }),
    );
  });
});
