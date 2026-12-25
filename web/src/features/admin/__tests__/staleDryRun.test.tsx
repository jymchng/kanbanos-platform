import { fireEvent, render, screen, within } from "@testing-library/react";
import { MemoryRouter, Route, Routes } from "react-router-dom";
import { beforeEach, describe, expect, it, vi } from "vitest";
import AutomationsPage from "../AutomationsPage";

const mocks = vi.hoisted(() => ({
  dryRunStaleAutomation: vi.fn(),
  getRoutingRuleSchema: vi.fn(),
  getAutomationCatalog: vi.fn(),
  listAutomations: vi.fn(),
}));

vi.mock("../tenantPermission", () => ({ useMayAdminister: () => true, NeedsPermission: () => null }));
vi.mock("@/lib/api", async (importOriginal) => ({ ...(await importOriginal<typeof import("@/lib/api")>()), ...mocks }));

const rule = (id: string, type: string) => ({
  id, key: id, name: `Rule ${id}`, enabled: true, trigger: { type, config: {} }, conditions: [], actions: [], problems: [],
});
const match = (n: number, already_fired: boolean) => ({
  task_id: `task-${n}`, title: `Card ${n}`, state_key: "ready", entered_at: "2026-12-01T10:00:00Z", stale_for: "72h0m0s", already_fired, actions: ["add_tag"],
});

async function open(name: string) {
  render(
    <MemoryRouter initialEntries={["/workspaces/w1/automations"]}>
      <Routes><Route path="/workspaces/:workspaceId/automations" element={<AutomationsPage />} /></Routes>
    </MemoryRouter>,
  );
  fireEvent.click(await screen.findByRole("button", { name: new RegExp(name) }));
}

beforeEach(() => {
  vi.clearAllMocks();
  mocks.getRoutingRuleSchema.mockResolvedValue({});
  mocks.getAutomationCatalog.mockResolvedValue({ triggers: [], actions: [] });
  mocks.listAutomations.mockResolvedValue([rule("stale", "task_stale"), rule("moved", "workflow_transition")]);
});

describe("dry run of a stale rule", () => {
  it("shows the total and says that the list is cut off", async () => {
    mocks.dryRunStaleAutomation.mockResolvedValue({
      automation_id: "stale", total: 40000, pending: 1, truncated: true, matches: [match(1, false), match(2, true)],
    });
    await open("Rule stale");
    fireEvent.click(screen.getByRole("button", { name: "Run dry run" }));
    expect((await screen.findByRole("status")).textContent).toBe(
      "Matching cards: 40,000. Not handled yet: 1. The first 2 are listed.",
    );
    expect(mocks.dryRunStaleAutomation).toHaveBeenCalledWith("stale");
    const items = within(screen.getByRole("list", { name: "Matching cards" })).getAllByRole("listitem");
    expect(items).toHaveLength(2);
    expect(within(items[0]).getByRole("link").getAttribute("href")).toBe("/workspaces/w1/tasks?task=task-1");
    expect(items[0].textContent).toContain("In this state since");
    expect(items[1].textContent).toContain("Already handled");
  });

  it("shows an error", async () => {
    mocks.dryRunStaleAutomation.mockRejectedValue(new Error("offline"));
    await open("Rule stale");
    fireEvent.click(screen.getByRole("button", { name: "Run dry run" }));
    expect((await screen.findByRole("alert")).textContent).toBe("offline");
  });

  it("is offered only for stale rules", async () => {
    await open("Rule moved");
    expect(screen.queryByRole("button", { name: "Run dry run" })).toBeNull();
  });
});
