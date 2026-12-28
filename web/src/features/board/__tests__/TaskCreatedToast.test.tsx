import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { MemoryRouter, useLocation } from "react-router-dom";
import { beforeEach, describe, expect, it, vi } from "vitest";
import type { Task } from "@/lib/api";
import { TaskCreatedToast } from "../TaskCreatedToast";

vi.mock("@/lib/api", async (importOriginal) => ({
  ...(await importOriginal<typeof import("@/lib/api")>()),
  triageTasks: vi.fn(),
}));
import { triageTasks } from "@/lib/api";

const pending = { id: "t1", number: 7, board_id: "b1", triage_state: "pending" } as Task;
const onDismiss = vi.fn();

function Where() {
  const { pathname, search } = useLocation();
  return <p data-testid="where">{pathname + search}</p>;
}

function show(task: Task, at = "/workspaces/w1") {
  render(
    <QueryClientProvider client={new QueryClient()}>
      <MemoryRouter initialEntries={[at]}>
        <TaskCreatedToast task={task} workspaceId="w1" onDismiss={onDismiss} />
        <Where />
      </MemoryRouter>
    </QueryClientProvider>,
  );
}

const where = () => screen.getByTestId("where").textContent;

describe("TaskCreatedToast", () => {
  beforeEach(() => {
    vi.mocked(triageTasks).mockReset();
    onDismiss.mockReset();
  });

  it("opens the card from any page", async () => {
    show(pending);
    await userEvent.click(screen.getByRole("button", { name: "Open" }));
    expect(where()).toBe("/workspaces/w1/tasks?task=t1");
    expect(onDismiss).toHaveBeenCalled();
  });

  it("opens the card over the board the user is on", async () => {
    show(pending, "/workspaces/w1/boards/b1?view=list");
    await userEvent.click(screen.getByRole("button", { name: "Open" }));
    expect(where()).toBe("/workspaces/w1/boards/b1?view=list&task=t1");
  });

  it("puts a waiting card on its board", async () => {
    vi.mocked(triageTasks).mockResolvedValue({ results: [{ task_id: "t1", task: pending }] } as never);
    show(pending);
    expect(screen.getByRole("status").textContent).toContain("waits in triage");
    await userEvent.click(screen.getByRole("button", { name: "Put on board" }));
    expect(triageTasks).toHaveBeenCalledWith({ action: "accept", task_ids: ["t1"] });
    expect(await screen.findByText(/#7 is on the board/)).toBeTruthy();
    expect(screen.queryByRole("button", { name: "Put on board" })).toBeNull();
  });

  it("says why the card stays in triage", async () => {
    vi.mocked(triageTasks).mockResolvedValue({ results: [{ task_id: "t1", error: "not allowed" }] } as never);
    show(pending);
    await userEvent.click(screen.getByRole("button", { name: "Put on board" }));
    expect((await screen.findByRole("alert")).textContent).toContain("still in triage: not allowed");
    expect(screen.getByRole("button", { name: "Put on board" })).toBeTruthy();
  });

  it("offers no board for a card without one or already accepted", () => {
    show({ ...pending, board_id: undefined } as Task);
    show({ ...pending, triage_state: "accepted" } as Task);
    expect(screen.queryByRole("button", { name: "Put on board" })).toBeNull();
  });
});
