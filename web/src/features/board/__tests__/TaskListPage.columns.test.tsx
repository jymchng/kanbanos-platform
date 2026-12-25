import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { render, screen } from "@testing-library/react";
import { MemoryRouter, Route, Routes } from "react-router-dom";
import { expect, it, vi } from "vitest";

vi.mock("@/features/task/TaskDrawer", () => ({ default: () => null }));
vi.mock("@/lib/api", async (o) => ({
  ...(await o<typeof import("@/lib/api")>()),
  listTasks: vi.fn(async () => {
    const items = [
      { id: "a", number: 1, title: "Card A", type_key: "task", state_key: "done", resolution: "wont_do", due_date: "2099-05-15T12:00:00Z" },
    ];
    return Object.assign(items, { items, total: 1 });
  }),
  listTaskTypes: vi.fn(async () => []),
  listComponents: vi.fn(async () => []),
  listReleaseVersions: vi.fn(async () => []),
  listIdentities: vi.fn(async () => []),
  listBoards: vi.fn(async () => []),
  listMilestones: vi.fn(async () => []),
  listSavedSearches: vi.fn(async () => ({ items: [] })),
}));

import TaskListPage from
 "../TaskListPage";
// Every row must fill the header exactly, or values land under the wrong column.
it.each(["", "?group=component"])("aligns task list rows with the header (%s)", async (query) => {
  render(
    <QueryClientProvider client={new QueryClient()}>
      <MemoryRouter initialEntries={[`/workspaces/w1/tasks${query}`]}>
        <Routes>
          <Route path="/workspaces/:workspaceId/tasks" element={<TaskListPage />} />
        </Routes>
      </MemoryRouter>
    </QueryClientProvider>,
  );
  const table = (await screen.findByText("Card A")).closest("table")!;
  const headers = [...table.querySelectorAll("th")].map((th) => th.textContent);
  const rows = [...table.querySelectorAll("tbody tr")];
  expect(rows).toHaveLength(query ? 2 : 1);
  for (const row of rows) {
    const width = [...row.querySelectorAll("td")].reduce((sum, td) => sum + td.colSpan, 0);
    expect(width).toBe(headers.length);
  }
  const cells = rows[rows.length - 1].querySelectorAll("td");
  expect(cells[headers.indexOf("Resolution")].textContent).toBe("wont do");
  expect(cells[headers.indexOf("Due")].textContent).toContain("2099");
});
