import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { beforeAll, beforeEach, describe, expect, it, vi } from "vitest";
import type { Task, TaskComment } from "@/lib/api";
import { ToastProvider } from "@/components/feedback/Toast";
import { forgetRemovedCard } from "@/features/realtime/removedCards";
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
    listTaskTypes: vi.fn(),
    revertTaskState: vi.fn(),
    searchIdentities: vi.fn(),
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
  listTaskTypes,
  revertTaskState,
  searchIdentities,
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
  it("says that a card is not available any more when it is gone", async () => {
    const { client, onClose } = renderDrawer();
    await screen.findByText("Drawer performance");
    vi.mocked(getTask).mockRejectedValue(new ApiError("task not found", "not_found", 404));
    forgetRemovedCard(client, { type: "task.updated", aggregate_id: "task-1", removed: true });
    expect((await screen.findByRole("alert")).textContent).toContain("This card is not available any more");
    expect(screen.queryByText("Drawer performance")).toBeNull();
    fireEvent.click(screen.getByRole("button", { name: "Close" }));
    expect(onClose).toHaveBeenCalled();
  });

  // The first import of a tab's code can take longer than findBy waits.
  beforeAll(async () => {
    await Promise.all([import("./TaskThread"), import("./TaskActivity"), import("./TaskTimeline"), import("./HandoffTimeline")]);
  }, 60_000);

  beforeEach(() => {
    vi.clearAllMocks();
    vi.mocked(getTask).mockResolvedValue(task);
    vi.mocked(getTaskTransitions).mockResolvedValue([]);
    vi.mocked(listTasks).mockResolvedValue(Object.assign([], { total: 0, items: [], limit: 5, offset: 0 }) as never);
    vi.mocked(transitionTask).mockResolvedValue(task);
    vi.mocked(listTaskTypes).mockResolvedValue([] as never);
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

  it("assigns the open card without leaving it", async () => {
    const user = userEvent.setup();
    vi.mocked(updateTask).mockResolvedValue({ ...task, assignee_ids: ["u-new"], version: 2 });
    vi.mocked(searchIdentities).mockResolvedValue({
      items: [{ id: "u-new", username: "bob", display_name: "Bob Builder" }],
      hasMore: false,
    } as never);
    renderDrawer();

    // The first render of the drawer and the people search are slow on a busy machine.
    const slow = { timeout: 5000 };
    await user.click(await screen.findByRole("button", { name: "Change assignees" }, slow));
    await user.click(await screen.findByRole("button", { name: "Bob Builder" }, slow));

    expect(updateTask).toHaveBeenCalledWith("task-1", { assignee_ids: ["u-new"] }, 1);
  }, 15_000);

  it("shows the tags of the card and removes one", async () => {
    vi.mocked(getTask).mockResolvedValue({ ...task, tags: ["typed", "by-rule"] });
    vi.mocked(updateTask).mockResolvedValue({ ...task, tags: ["typed"], version: 2 });
    renderDrawer();
    fireEvent.click(await screen.findByRole("button", { name: "Remove tag by-rule" }, { timeout: 5000 }));
    await waitFor(() => expect(updateTask).toHaveBeenCalledWith("task-1", { tags: ["typed"] }, 1));
    expect(await screen.findByText('Tag "by-rule" removed')).toBeTruthy();
  }, 15_000);

  it("keeps the thread and timeline lazy until their tabs open", async () => {
    const user = userEvent.setup();
    renderDrawer();

    await waitFor(() => expect(getTask).toHaveBeenCalledTimes(1));
    expect(listTaskComments).not.toHaveBeenCalled();
    expect(listTaskHistory).not.toHaveBeenCalled();
    expect(listTaskHandoffs).not.toHaveBeenCalled();

    await user.click(await screen.findByRole("tab", { name: /Handoffs/ }));
    await waitFor(() => expect(listTaskHandoffs).toHaveBeenCalledTimes(1));

    await user.click(await screen.findByRole("tab", { name: "Comments" }));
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

    await user.click(await screen.findByRole("tab", { name: "Comments" }));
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

  it("offers the moves above the tabs, whichever tab is open", async () => {
    const user = userEvent.setup();
    vi.mocked(getTaskTransitions).mockResolvedValue([{ key: "start", from: "ready", to: "doing", label: "Start" }]);
    renderDrawer();
    const move = await screen.findByRole("button", { name: "Start" });
    const tab = screen.getByRole("tab", { name: "Comments" });
    expect(move.compareDocumentPosition(tab) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
    await user.click(tab);
    expect(screen.getByRole("button", { name: "Start" })).toBeTruthy();
  });

  // The search for the original also finds the card itself, which is no choice.
  const findOriginal = () =>
    vi.mocked(listTasks).mockImplementation(async (params) =>
      Object.assign([], { items: params?.find ? [task, { ...task, id: "task-2", number: 58, title: "Original" }] : [], total: 0 }) as never,
    );

  it("changes the priority and the due date together and keeps the keyboard focus", async () => {
    const user = userEvent.setup();
    vi.mocked(updateTask).mockImplementation(async (_id, input) => ({ ...task, version: 2, ...input }) as Task);
    renderDrawer();

    const priority = await screen.findByLabelText("Priority");
    await user.selectOptions(priority, "high");
    fireEvent.change(screen.getByLabelText("Due date"), { target: { value: "2027-01-15" } });
    screen.getByRole("button", { name: "Save" }).focus();
    await user.keyboard("{Enter}");

    await waitFor(() =>
      expect(updateTask).toHaveBeenCalledWith("task-1", { priority: "high", due_date: new Date(2027, 0, 15).toISOString() }, 1),
    );
    await waitFor(() => expect(document.activeElement).toBe(priority));
  });

  it("removes a due date", async () => {
    const user = userEvent.setup();
    vi.mocked(getTask).mockResolvedValue({ ...task, due_date: new Date(2027, 0, 15).toISOString() });
    vi.mocked(updateTask).mockResolvedValue({ ...task, version: 2 });
    renderDrawer();

    fireEvent.change(await screen.findByLabelText("Due date"), { target: { value: "" } });
    await user.click(screen.getByRole("button", { name: "Save" }));
    await waitFor(() => expect(updateTask).toHaveBeenCalledWith("task-1", { clear_due_date: true }, 1));
  });

  it("names who changed the card when a save conflicts, and re-applies that save", async () => {
    const user = userEvent.setup();
    const bob = "a1000000-0000-4000-8000-000000000002";
    vi.mocked(listIdentitiesByIds).mockResolvedValue(
      Object.assign([{ id: bob, display_name: "Bob Builder" }], { items: [], total: 1 }) as never,
    );
    vi.mocked(updateTask)
      .mockRejectedValueOnce(new ApiError("changed", "concurrency_conflict", 409, { current_version: 5, actor: { id: bob, type: "human" } }))
      .mockResolvedValue({ ...task, version: 6, priority: "low" });
    renderDrawer();

    await user.selectOptions(await screen.findByLabelText("Priority"), "low");
    await user.click(screen.getByRole("button", { name: "Save" }));
    const dialog = await screen.findByRole("dialog", { name: /This card changed/ });
    expect(await within(dialog).findByText("Bob Builder")).toBeTruthy();
    await user.click(within(dialog).getByRole("button", { name: "Re-apply my edit" }));
    await waitFor(() => expect(updateTask).toHaveBeenLastCalledWith("task-1", { priority: "low" }, 1));
  });

  it("collects a resolution before a terminal transition", async () => {
    const user = userEvent.setup();
    findOriginal();
    vi.mocked(getTaskTransitions).mockResolvedValue([
      { key: "finish", from: "ready", to: "done", label: "Finish", to_terminal: true, require_resolution: true },
    ]);
    renderDrawer();

    await user.click(await screen.findByRole("button", { name: "Finish" }));

    const confirm = screen.getByRole("button", { name: "Confirm" }) as HTMLButtonElement;
    expect(confirm.disabled).toBe(true);
    await user.selectOptions(screen.getByLabelText("Resolution"), "duplicate");
    await user.type(screen.getByLabelText("Duplicate of"), "orig");
    await user.click(await screen.findByRole("button", { name: /#58 Original/ }));
    expect(confirm.disabled).toBe(false);
    await user.click(confirm);

    await waitFor(() =>
      expect(transitionTask).toHaveBeenCalledWith("task-1", "finish", undefined, undefined, undefined, {
        resolution: "duplicate",
        duplicateOfTaskId: "task-2",
      }),
    );
  });

  it("opens one dialog for a transition with required fields", async () => {
    const user = userEvent.setup();
    vi.mocked(getTaskTransitions).mockResolvedValue([
      { key: "send", from: "ready", to: "qa", label: "Send", required_fields: ["summary"] },
    ]);
    renderDrawer();

    await user.click(await screen.findByRole("button", { name: "Send" }));

    expect(screen.getAllByRole("dialog", { name: "Send" })).toHaveLength(1);
  });

  describe("closing transition with required fields", () => {
    const finish = {
      key: "finish",
      from: "ready",
      to: "done",
      label: "Finish",
      to_terminal: true,
      require_resolution: true,
      required_fields: ["summary"],
    };

    it("sends the fields and the resolution in one request", async () => {
      const user = userEvent.setup();
      findOriginal();
      vi.mocked(getTaskTransitions).mockResolvedValue([finish]);
      renderDrawer();

      await user.click(await screen.findByRole("button", { name: "Finish" }));
      await user.type(screen.getByLabelText(/summary/), "Shipped");
      await user.selectOptions(screen.getByLabelText("Resolution"), "duplicate");
      await user.type(screen.getByLabelText("Duplicate of"), "orig");
      await user.click(await screen.findByRole("button", { name: /#58 Original/ }));
      await user.click(screen.getByRole("button", { name: "Confirm move" }));

      await waitFor(() => expect(transitionTask).toHaveBeenCalledTimes(1));
      expect(transitionTask).toHaveBeenCalledWith("task-1", "finish", undefined, { summary: "Shipped" }, undefined, {
        resolution: "duplicate",
        duplicateOfTaskId: "task-2",
      });
      await waitFor(() => expect(screen.queryByRole("dialog", { name: "Finish" })).toBeNull());
    });

    it("keeps the typed input when the server rejects the move", async () => {
      const user = userEvent.setup();
      findOriginal();
      vi.mocked(getTaskTransitions).mockResolvedValue([finish]);
      vi.mocked(transitionTask).mockRejectedValueOnce(
        new ApiError("duplicate_of_task_id does not reference a task in this tenant", "validation_failed", 422),
      );
      renderDrawer();

      await user.click(await screen.findByRole("button", { name: "Finish" }));
      await user.type(screen.getByLabelText(/summary/), "Shipped");
      await user.selectOptions(screen.getByLabelText("Resolution"), "duplicate");
      await user.type(screen.getByLabelText("Duplicate of"), "orig");
      await user.click(await screen.findByRole("button", { name: /#58 Original/ }));
      await user.click(screen.getByRole("button", { name: "Confirm move" }));

      const dialog = await screen.findByRole("dialog", { name: "Finish" });
      expect((await within(dialog).findByRole("alert")).textContent).toContain("does not reference a task");
      expect((screen.getByLabelText(/summary/) as HTMLInputElement).value).toBe("Shipped");
      expect((screen.getByLabelText("Resolution") as HTMLSelectElement).value).toBe("duplicate");
      expect(screen.getByText("#58 Original")).toBeTruthy();
    });
  });

  describe("revert from the Activity tab", () => {
    async function openRevert(user: ReturnType<typeof userEvent.setup>) {
      vi.mocked(listTaskHistory).mockResolvedValue({
        items: [
          {
            id: "h1",
            task_id: "task-1",
            from_state: "backlog",
            to_state: "ready",
            transition_key: "start",
            actor_type: "human",
            actor_id: "u1",
            at: "2026-01-01T00:00:00Z",
          },
        ],
        nextCursor: null,
        hasMore: false,
        limit: 30,
      } as never);
      renderDrawer();
      await user.click(await screen.findByRole("tab", { name: /Activity/ }));
      const opener = await screen.findByRole("button", { name: "Revert to backlog" });
      await user.click(opener);
      return { opener, dialog: await screen.findByRole("dialog", { name: /^Revert #57/ }) };
    }

    it("opens at once and returns focus to its button on cancel", async () => {
      const user = userEvent.setup();
      const { opener, dialog } = await openRevert(user);
      expect(document.activeElement).toBe(within(dialog).getByLabelText("Revert reason"));

      await user.click(within(dialog).getByRole("button", { name: "Keep card" }));

      expect(screen.queryByRole("dialog", { name: /^Revert #57/ })).toBeNull();
      expect(document.activeElement).toBe(opener);
    });

    it("returns focus to its button after the revert", async () => {
      const user = userEvent.setup();
      vi.mocked(revertTaskState).mockResolvedValue({ ...task, state_key: "backlog", version: 2 });
      const { opener, dialog } = await openRevert(user);
      await user.type(within(dialog).getByLabelText("Revert reason"), "Moved too early");
      await user.click(within(dialog).getByRole("button", { name: "Revert to backlog" }));

      await waitFor(() => expect(screen.queryByRole("dialog", { name: /^Revert #57/ })).toBeNull());
      expect(revertTaskState).toHaveBeenCalledWith("task-1", {
        history_id: "h1",
        expected_version: 1,
        reason: "Moved too early",
      });
      expect(document.activeElement).toBe(opener);
    });
  });
});
