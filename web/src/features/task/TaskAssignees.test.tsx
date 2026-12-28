import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { beforeEach, describe, expect, it, vi } from "vitest";
import { ToastProvider } from "@/components/feedback/Toast";
import type { Task } from "@/lib/api";
import { TaskAssignees } from "./TaskAssignees";

vi.mock("@/lib/api", async (importOriginal) => ({
  ...(await importOriginal<typeof import("@/lib/api")>()),
  getSessionIdentity: () => ({ id: "u-me", username: "me" }),
  searchIdentities: vi.fn(async () => ({
    items: [{ id: "u-bob", username: "bob", display_name: "Bob" }],
    hasMore: false,
  })),
  triageTasks: vi.fn(),
  updateTask: vi.fn(),
}));
import { ApiError, triageTasks, updateTask } from "@/lib/api";

const task = { id: "t1", version: 4, assignee_ids: ["u-bob"], triage_state: "accepted" } as Task;

function show(patch: Partial<Task> = {}) {
  render(
    <QueryClientProvider client={new QueryClient()}>
      <ToastProvider>
        <TaskAssignees task={{ ...task, ...patch }} nameOf={(id) => (id === "u-bob" ? "Bob" : id)} />
      </ToastProvider>
    </QueryClientProvider>,
  );
}

describe("TaskAssignees", () => {
  beforeEach(() => {
    vi.mocked(updateTask).mockReset().mockResolvedValue(task);
    vi.mocked(triageTasks).mockReset();
  });

  it("assigns the card to me in one click, next to who has it", async () => {
    show();
    await userEvent.click(screen.getByRole("button", { name: "Assign to me" }));
    expect(updateTask).toHaveBeenCalledWith("t1", { assignee_ids: ["u-bob", "u-me"] }, 4);
    await screen.findByText("Assignees updated");
  });

  it("removes and adds people from the picker", async () => {
    show();
    await userEvent.click(screen.getByRole("button", { name: "Change assignees" }));
    await userEvent.click(await screen.findByRole("button", { name: "Bob", pressed: true }));
    expect(updateTask).toHaveBeenCalledWith("t1", { assignee_ids: [] }, 4);
  });

  it("takes a waiting card out of triage when it is assigned", async () => {
    vi.mocked(triageTasks).mockResolvedValue({ results: [{ task_id: "t1", task }], succeeded: 1, failed: 0 });
    show({ triage_state: "pending", assignee_ids: [] });
    await userEvent.click(screen.getByRole("button", { name: "Assign to me" }));
    expect(triageTasks).toHaveBeenCalledWith({ action: "assign", task_ids: ["t1"], assignee_ids: ["u-me"] });
    expect(updateTask).not.toHaveBeenCalled();
  });

  it("warns about an assignee who cannot see the card", () => {
    show();
    expect(screen.queryByRole("status")).toBeNull();
    show({ assignees_without_access: ["u-bob"] });
    expect(screen.getByRole("status").textContent).toContain("Bob cannot see this card: no role covers it.");
  });

  it("says what to do when someone else changed the card", async () => {
    vi.mocked(updateTask).mockRejectedValue(new ApiError("conflict", "concurrency_conflict", 409));
    show();
    await userEvent.click(screen.getByRole("button", { name: "Assign to me" }));
    await waitFor(() => expect(screen.getByText(/please try again/)).toBeTruthy());
  });
});
