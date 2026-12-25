import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act, createEvent, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { createMemoryRouter, RouterProvider } from "react-router-dom";
import { beforeEach, describe, expect, it, vi } from "vitest";
import { Drawer } from "@/components/ui/Drawer";

// The real Drawer brings the real focus trap; the task inside is irrelevant.
vi.mock("@/features/task/TaskDrawer", () => ({
  default: ({ taskId, onClose }: { taskId: string | null; onClose: () => void }) =>
    taskId ? (
      <Drawer open onClose={onClose} title={`Task ${taskId}`}>
        <button type="button">Inside</button>
      </Drawer>
    ) : null,
}));
vi.mock("@/lib/api", async (importOriginal) => {
  const empty = async () => [];
  return {
    ...(await importOriginal<typeof import("@/lib/api")>()),
    listTasks: vi.fn(),
    listTaskTypes: vi.fn(empty),
    listComponents: vi.fn(async () => [
      { id: "c1", name: "Api", key: "api" },
      { id: "c2", name: "Web", key: "web" },
    ]),
    listReleaseVersions: vi.fn(empty),
    listIdentities: vi.fn(empty),
    listBoards: vi.fn(empty),
    listMilestones: vi.fn(empty),
    listSavedSearches: vi.fn(async () => ({ items: [] })),
  };
});

import { listTasks } from "@/lib/api";
import TaskListPage from "../TaskListPage";

function serve(componentOfB = "c1") {
  const items = [
    { id: "a", number: 1, title: "Card A", type_key: "task", state_key: "ready", component_ids: ["c1"] },
    { id: "b", number: 2, title: "Card B", type_key: "task", state_key: "ready", component_ids: [componentOfB] },
  ];
  vi.mocked(listTasks).mockResolvedValue(Object.assign(items, { items, total: 2, limit: 100, offset: 0 }) as never);
}

async function openPage(query = "") {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  const router = createMemoryRouter([{ path: "/workspaces/:workspaceId/tasks", element: <TaskListPage /> }], {
    initialEntries: [`/workspaces/w1/tasks${query}`],
  });
  render(
    <QueryClientProvider client={client}>
      <RouterProvider router={router} />
    </QueryClientProvider>,
  );
  await screen.findByText("Card B");
  return { client, router };
}

const link = (name = "Card B") => screen.getByRole("link", { name });
const closePanel = () => userEvent.click(screen.getByRole("button", { name: "Close panel" }));

describe("opening cards from the task list", () => {
  beforeEach(() => serve());

  it("opens from the keyboard and returns focus to the row", async () => {
    await openPage();
    screen.getByRole("button", { name: "Copy link" }).focus();
    await userEvent.tab();
    expect(document.activeElement).toBe(link("Card A"));
    await userEvent.tab();
    expect(document.activeElement).toBe(link());
    await userEvent.keyboard("{Enter}");
    expect(screen.getByRole("dialog", { name: "Task b" })).toBeTruthy();
    await closePanel();
    expect(screen.queryByRole("dialog")).toBeNull();
    expect(document.activeElement).toBe(link());
  });

  it("returns focus to the row after a click anywhere on it", async () => {
    await openPage();
    await userEvent.click(screen.getByText("#2"));
    expect(screen.getByRole("dialog", { name: "Task b" })).toBeTruthy();
    await closePanel();
    expect(document.activeElement).toBe(link());
  });

  it("returns focus to the row when a refetch moved it to another group", async () => {
    const { client } = await openPage("?group=component");
    const before = link();
    before.focus();
    await userEvent.keyboard("{Enter}");
    serve("c2");
    await act(async () => void (await client.invalidateQueries({ queryKey: ["tasks"] })));
    await waitFor(() => expect(link()).not.toBe(before));
    await closePanel();
    expect(document.activeElement).toBe(link());
  });

  it("links to the card and leaves modified clicks to the browser", async () => {
    await openPage("?state=ready");
    expect(link().getAttribute("href")).toBe("/workspaces/w1/tasks?state=ready&task=b");
    const click = createEvent.click(link(), { ctrlKey: true });
    // jsdom cannot open a tab; cancel after React has seen the event.
    let handledByPage = false;
    window.addEventListener("click", (event) => { handledByPage = event.defaultPrevented; event.preventDefault(); }, { once: true });
    fireEvent(link(), click);
    expect(handledByPage).toBe(false);
    expect(screen.queryByRole("dialog")).toBeNull();
  });

  it("does not open a card when a control inside its row is used", async () => {
    await openPage();
    const row = link().closest("tr")!;
    const checkbox = document.createElement("input");
    checkbox.type = "checkbox";
    row.cells[0].append(checkbox);
    await userEvent.click(checkbox);
    expect(checkbox.checked).toBe(true);
    expect(screen.queryByRole("dialog")).toBeNull();
  });

  it("keeps the rows table rows", async () => {
    await openPage();
    const rows = within(screen.getByRole("table")).getAllByRole("row");
    expect(rows).toHaveLength(3);
    expect(rows.every((row) => !row.hasAttribute("role") && !row.hasAttribute("tabindex"))).toBe(true);
  });
});
