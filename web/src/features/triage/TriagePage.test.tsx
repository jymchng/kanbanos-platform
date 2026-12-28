import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { MemoryRouter, Route, Routes } from "react-router-dom";
import { beforeEach, describe, expect, it, vi } from "vitest";
import TriagePage from "./TriagePage";

const { listTasks, listTriage, triageTasks } = vi.hoisted(() => ({
  listTasks: vi.fn(),
  listTriage: vi.fn(),
  triageTasks: vi.fn(),
}));

vi.mock("@/lib/api", () => ({
  listTasks,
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
  listTasks.mockReset();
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

  const inbox = (...cards: ReturnType<typeof card>[]) =>
    Object.assign(cards, { total: cards.length, items: cards, limit: 100, offset: 0 });
  const [first, second] = [card("a", 1, "First incoming"), card("b", 2, "Second incoming")];
  /** The buttons of the cards; the toolbar has the same names before them. */
  const rowButton = (name: string, row: number) =>
    within(screen.getAllByRole("listitem")[row]).getByRole("button", { name });

  it("accepts a card with one click and hands the focus to the next card", async () => {
    listTriage.mockResolvedValueOnce(inbox(first, second)).mockResolvedValue(inbox(second));
    triageTasks.mockResolvedValue({ succeeded: 1, failed: 0, results: [{ task_id: "a", task: first }] });
    renderPage();
    await screen.findByText("First incoming");
    await userEvent.click(rowButton("Accept", 0));
    expect(triageTasks).toHaveBeenCalledWith({ action: "accept", task_ids: ["a"] });
    expect(screen.queryByRole("dialog")).toBeNull();
    expect(await screen.findByText(/#1 accepted/)).toBeTruthy();
    await waitFor(() => expect(screen.queryByText("First incoming")).toBeNull());
    await waitFor(() => expect(document.activeElement).toBe(rowButton("Accept", 0)));
  });

  it("keeps a card that was not accepted and says why", async () => {
    listTriage.mockResolvedValue(inbox(first));
    triageTasks.mockResolvedValue({ succeeded: 0, failed: 1, results: [{ task_id: "a", error: "not allowed" }] });
    renderPage();
    await screen.findByText("First incoming");
    await userEvent.click(rowButton("Accept", 0));
    expect(await screen.findByText("#1 was not accepted: not allowed")).toBeTruthy();
    expect(await within(screen.getAllByRole("listitem")[0]).findByRole("button", { name: "Accept" })).toBeTruthy();
  });

  it("finds the original of a duplicate by its text, without offering the card itself", async () => {
    listTriage.mockResolvedValue(inbox(first));
    listTasks.mockResolvedValue({ items: [first, card("o", 7, "The original")], total: 2 });
    triageTasks.mockResolvedValue({ succeeded: 1, failed: 0, results: [{ task_id: "a", task: first }] });
    renderPage();
    await screen.findByText("First incoming");
    await userEvent.click(rowButton("Duplicate", 0));
    const dialog = screen.getByRole("dialog");
    const confirm = within(dialog).getByRole("button", { name: "Mark duplicate" }) as HTMLButtonElement;
    expect(confirm.disabled).toBe(true);
    await userEvent.type(within(dialog).getByRole("textbox", { name: "Original card" }), "orig");
    const original = await within(dialog).findByRole("button", { name: /#7 The original/ });
    expect(within(dialog).queryByRole("button", { name: /First incoming/ })).toBeNull();
    expect(listTasks.mock.calls[0][0]).toEqual({ workspace_id: "w1", find: "orig", limit: 8 });
    await userEvent.click(original);
    expect(document.activeElement).toBe(within(dialog).getByRole("button", { name: "Change" }));
    await userEvent.click(confirm);
    await waitFor(() => expect(triageTasks).toHaveBeenCalled());
    expect(triageTasks.mock.calls[0][0]).toMatchObject({
      action: "duplicate",
      task_ids: ["a"],
      duplicate_of_task_id: "o",
    });
  });
});
