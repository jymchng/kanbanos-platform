import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { MemoryRouter, Route, Routes } from "react-router-dom";
import { beforeEach, describe, expect, it, vi } from "vitest";
import TriagePage from "./TriagePage";

const { listTriage, triageTasks } = vi.hoisted(() => ({
  listTriage: vi.fn(),
  triageTasks: vi.fn(),
}));

vi.mock("@/lib/api", () => ({
  listTriage,
  triageTasks,
  searchIdentities: vi.fn(),
}));

const card = (id: string, number: number, title: string) => ({
  id,
  number,
  title,
  type_key: "task",
  state_key: "backlog",
  workflow_key: "software_dev",
  workflow_version: 1,
  workspace_id: "w1",
  tenant_id: "t1",
  creator_id: "u1",
  triage_state: "pending",
  version: 1,
  created_at: "2026-01-01T00:00:00Z",
  updated_at: "2026-01-01T00:00:00Z",
});

function renderPage() {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  return render(
    <QueryClientProvider client={client}>
      <MemoryRouter initialEntries={["/workspaces/w1/triage"]}>
        <Routes>
          <Route path="/workspaces/:workspaceId/triage" element={<TriagePage />} />
        </Routes>
      </MemoryRouter>
    </QueryClientProvider>,
  );
}

beforeEach(() => {
  listTriage.mockReset();
  triageTasks.mockReset();
});

describe("TriagePage", () => {
  it("renders the inbox and applies one decision to a bulk selection", async () => {
    listTriage.mockResolvedValue(
      Object.assign([card("a", 1, "First incoming"), card("b", 2, "Second incoming")], {
        total: 2,
        items: [],
        limit: 100,
        offset: 0,
      }),
    );
    triageTasks.mockResolvedValue({
      succeeded: 2,
      failed: 0,
      results: [
        { task_id: "a", task: card("a", 1, "First incoming") },
        { task_id: "b", task: card("b", 2, "Second incoming") },
      ],
    });
    const user = userEvent.setup();
    renderPage();

    await screen.findByText("First incoming");
    await user.click(screen.getByRole("checkbox", { name: "Select First incoming" }));
    await user.click(screen.getByRole("checkbox", { name: "Select Second incoming" }));
    const count = screen.getByText("2 selected");
    expect(count.closest('[role="status"]')).toBeTruthy();
    expect(count.closest('[role="status"]')?.getAttribute("aria-live")).toBe("polite");

    // The toolbar's bulk Accept comes before the per-card buttons.
    await user.click(screen.getAllByRole("button", { name: "Accept" })[0]);
    const dialog = await screen.findByRole("dialog");
    expect(within(dialog).getByText("Accept 2 cards")).toBeTruthy();
    await user.click(within(dialog).getByRole("button", { name: "Accept" }));

    await waitFor(() =>
      expect(triageTasks.mock.calls[0]?.[0]).toEqual({
        action: "accept",
        task_ids: ["a", "b"],
        assignee_ids: undefined,
        duplicate_of_task_id: undefined,
        note: undefined,
      }),
    );
    await screen.findByText("2 cards updated");
  });
});
