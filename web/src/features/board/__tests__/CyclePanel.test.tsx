import { fireEvent, render, screen, waitFor } from "@testing-library/react";
import { MemoryRouter } from "react-router-dom";
import { beforeEach, describe, expect, it, vi } from "vitest";
import type { Card, Cycle, CycleBurndown, CycleTask } from "@/lib/api";
import { CyclePanel } from "../CyclePanel";

const mocks = vi.hoisted(() => ({
  listCycles: vi.fn(),
  getBoardVelocity: vi.fn(),
  getCycleBurndown: vi.fn(),
  listCycleTasks: vi.fn(),
  assignTaskToCycle: vi.fn(),
  unassignTaskFromCycle: vi.fn(),
  rollForwardCycle: vi.fn(),
  createCycle: vi.fn(),
}));

vi.mock("@/lib/api", async (importOriginal) => {
  const actual = await importOriginal<typeof import("@/lib/api")>();
  return { ...actual, ...mocks };
});

const cycles: Cycle[] = [
  {
    id: "c1", tenant_id: "t1", board_id: "b1", name: "Sprint 1", status: "active",
    starts_at: "2026-01-01T00:00:00Z", ends_at: "2026-01-14T00:00:00Z",
    created_at: "2026-01-01T00:00:00Z", updated_at: "2026-01-01T00:00:00Z",
  },
  {
    id: "c2", tenant_id: "t1", board_id: "b1", name: "Sprint 2", status: "planned",
    starts_at: "2026-01-15T00:00:00Z", ends_at: "2026-01-28T00:00:00Z",
    created_at: "2026-01-01T00:00:00Z", updated_at: "2026-01-01T00:00:00Z",
  },
];

const burndown: CycleBurndown = {
  cycle_id: "c1",
  committed: 3,
  completed: 2,
  points: [
    { date: "2026-01-01", remaining: 3, completed: 0, ideal: 3 },
    { date: "2026-01-02", remaining: 1, completed: 2, ideal: 1.5 },
  ],
};

const cards: Card[] = [
  { id: "task-1", number: 1, title: "Fix login", type_key: "task", state_key: "backlog", version: 1 },
  { id: "task-2", number: 2, title: "Add tests", type_key: "task", state_key: "ready", version: 1 },
];

const cycleTask: CycleTask = {
  id: "task-1", number: 1, title: "Fix login", state_key: "done",
  workflow_key: "software_dev", workflow_version: 1, updated_at: "2026-01-02T00:00:00Z",
};

function setup() {
  mocks.listCycles.mockResolvedValue(cycles);
  mocks.getBoardVelocity.mockResolvedValue({
    board_id: "b1",
    average: 2,
    cycles: [{ cycle_id: "c1", name: "Sprint 1", committed: 3, completed: 2, velocity: 2 }],
  });
  mocks.getCycleBurndown.mockResolvedValue(burndown);
  mocks.listCycleTasks.mockResolvedValue([]);
  mocks.assignTaskToCycle.mockResolvedValue(undefined);
  mocks.unassignTaskFromCycle.mockResolvedValue(undefined);
  mocks.rollForwardCycle.mockResolvedValue({ from_cycle_id: "c1", to_cycle_id: "c2", moved: 2 });
}

async function openPanel() {
  render(<CyclePanel boardId="b1" cards={cards} openTaskId={null} onOpenCard={() => {}} />, { wrapper: MemoryRouter });
  await waitFor(() => expect(mocks.listCycles).toHaveBeenCalled());
  fireEvent.click(screen.getByRole("button", { name: /Cycles/ }));
  await waitFor(() => expect(screen.getByTestId("burndown-remaining")).toBeTruthy());
}

describe("CyclePanel", () => {
  beforeEach(() => {
    for (const mock of Object.values(mocks)) mock.mockReset();
    setup();
  });

  it("renders the cycle picker, burndown and velocity", async () => {
    await openPanel();
    expect((screen.getByLabelText("Cycle") as HTMLSelectElement).value).toBe("c1");
    expect(screen.getByRole("option", { name: "Sprint 2" })).toBeTruthy();
    expect(screen.getByTestId("burndown-remaining").getAttribute("points")).not.toBe("");
    expect(screen.getByTestId("burndown-ideal")).toBeTruthy();
    expect(screen.getByText("Average velocity")).toBeTruthy();
    expect(screen.getByTestId("velocity-average").textContent).toBe("2");
    expect(screen.getByText(/2 of 3 completed · 1 remaining/)).toBeTruthy();
  });

  it("reloads the burndown when another cycle is picked", async () => {
    await openPanel();
    fireEvent.change(screen.getByLabelText("Cycle"), { target: { value: "c2" } });
    await waitFor(() => expect(mocks.getCycleBurndown).toHaveBeenCalledWith("c2"));
  });

  it("assigns a card and removes it again", async () => {
    mocks.listCycleTasks.mockResolvedValueOnce([]).mockResolvedValue([cycleTask]);
    await openPanel();
    fireEvent.change(screen.getByLabelText("Card to assign"), { target: { value: "task-1" } });
    fireEvent.click(screen.getByRole("button", { name: "Assign to cycle" }));
    await waitFor(() => expect(mocks.assignTaskToCycle).toHaveBeenCalledWith("c1", "task-1"));
    await waitFor(() => expect(screen.getByLabelText("Cards in cycle")).toBeTruthy());

    fireEvent.click(screen.getByRole("button", { name: "Remove Fix login from cycle" }));
    await waitFor(() => expect(mocks.unassignTaskFromCycle).toHaveBeenCalledWith("c1", "task-1"));
  });

  it("rolls incomplete cards forward and switches to the target cycle", async () => {
    await openPanel();
    fireEvent.click(screen.getByRole("button", { name: "Roll incomplete cards forward" }));
    await waitFor(() => expect(mocks.rollForwardCycle).toHaveBeenCalledWith("c1"));
    await waitFor(() => expect(screen.getByText(/Rolled 2 incomplete cards/)).toBeTruthy());
    expect((screen.getByLabelText("Cycle") as HTMLSelectElement).value).toBe("c2");
  });

  it("creates a cycle from the name and date fields", async () => {
    mocks.createCycle.mockResolvedValue({ ...cycles[1], id: "c3", name: "Sprint 3" });
    await openPanel();
    fireEvent.change(screen.getByLabelText("New cycle name"), { target: { value: "Sprint 3" } });
    fireEvent.change(screen.getByLabelText("New cycle start"), { target: { value: "2026-02-01" } });
    fireEvent.change(screen.getByLabelText("New cycle end"), { target: { value: "2026-02-14" } });
    fireEvent.click(screen.getByRole("button", { name: "Create cycle" }));
    await waitFor(() =>
      expect(mocks.createCycle).toHaveBeenCalledWith(
        "b1",
        expect.objectContaining({ name: "Sprint 3", starts_at: "2026-02-01T00:00:00.000Z" }),
      ),
    );
  });
});
