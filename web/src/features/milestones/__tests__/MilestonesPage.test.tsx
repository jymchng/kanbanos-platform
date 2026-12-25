import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { MemoryRouter, Route, Routes } from "react-router-dom";
import { beforeEach, describe, expect, it, vi } from "vitest";
import type { Milestone } from "@/lib/api";

vi.mock("@/lib/api", async (importOriginal) => ({
  ...(await importOriginal<typeof import("@/lib/api")>()),
  listMilestones: vi.fn(),
  updateMilestone: vi.fn(),
  deleteMilestone: vi.fn(),
}));

import { deleteMilestone, listMilestones, updateMilestone } from "@/lib/api";
import MilestonesPage from "../MilestonesPage";

const milestone: Milestone = {
  id: "m1",
  tenant_id: "t1",
  workspace_id: "w1",
  name: "1.1 release",
  version: "v1.1.0",
  description: "Spring release",
  due_date: "2026-03-01T00:00:00Z",
  closed_at: null,
  created_at: "2026-01-01T00:00:00Z",
  updated_at: "2026-01-01T00:00:00Z",
  total: 2,
  open: 0,
  closed: 2,
  overdue: false,
};

function renderPage(item: Milestone = milestone) {
  vi.mocked(listMilestones).mockResolvedValue([item]);
  render(
    <QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}>
      <MemoryRouter initialEntries={["/workspaces/w1/milestones"]}>
        <Routes>
          <Route path="/workspaces/:workspaceId/milestones" element={<MilestonesPage />} />
        </Routes>
      </MemoryRouter>
    </QueryClientProvider>,
  );
}

describe("MilestonesPage", () => {
  beforeEach(() => {
    vi.clearAllMocks();
    vi.mocked(updateMilestone).mockResolvedValue(milestone);
  });

  // The milestone PUT replaces every field, so an omitted one is erased.
  it.each([
    { action: "Close", closedAt: null, closed: true },
    { action: "Reopen", closedAt: "2026-02-01T00:00:00Z", closed: false },
  ])("$action keeps the version, description and due date", async ({ action, closedAt, closed }) => {
    renderPage({ ...milestone, closed_at: closedAt });
    await userEvent.click(await screen.findByRole("button", { name: action }));
    await waitFor(() =>
      expect(updateMilestone).toHaveBeenCalledWith("m1", {
        name: "1.1 release",
        version: "v1.1.0",
        description: "Spring release",
        due_date: "2026-03-01T00:00:00Z",
        closed,
      }),
    );
  });

  it.each([
    { action: "Close", closedAt: null, message: "Could not close 1.1 release: forbidden" },
    { action: "Reopen", closedAt: "2026-02-01T00:00:00Z", message: "Could not reopen 1.1 release: forbidden" },
  ])("announces a failed $action", async ({ action, closedAt, message }) => {
    vi.mocked(updateMilestone).mockRejectedValue(new Error("forbidden"));
    renderPage({ ...milestone, closed_at: closedAt });
    await userEvent.click(await screen.findByRole("button", { name: action }));
    expect((await screen.findByRole("alert")).textContent).toBe(message);
  });

  it("announces a failed delete and clears it on the next action", async () => {
    vi.mocked(deleteMilestone).mockRejectedValue(new Error("forbidden"));
    renderPage();
    await userEvent.click(await screen.findByRole("button", { name: "Delete" }));
    expect((await screen.findByRole("alert")).textContent).toBe("Could not delete 1.1 release: forbidden");
    await userEvent.click(screen.getByRole("button", { name: "Close" }));
    await waitFor(() => expect(screen.queryByRole("alert")).toBeNull());
  });
});
