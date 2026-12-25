import { fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { MemoryRouter } from "react-router-dom";
import { beforeEach, expect, it, vi } from "vitest";
import { api, ApiError, type BoardDefinition } from "@/lib/api";
import BoardDesignerPage from "../BoardDesignerPage";

vi.mock("@/features/board/useCanCreateBoard", () => ({ useCanCreateBoard: () => ({ canCreate: true }) }));
vi.mock("@/lib/api", async (importActual) => ({
  ...(await importActual<typeof import("@/lib/api")>()),
  api: { put: vi.fn() },
  listWorkspaces: async () => ({ items: [{ id: "w1", name: "Main" }] }),
  listWorkflows: async () => ({ items: [] }),
  listTaskTypes: async () => ({ items: [] }),
  listBoards: async () => ({ items: [structuredClone(stored)] }),
  getBoardSnapshot: async () => ({ definition: structuredClone(stored) }),
}));

const column = (key: string, label: string) => ({ key, label, state_keys: [key], position: 0 });

let stored: BoardDefinition;

beforeEach(() => {
  stored = {
    id: "b1", tenant_id: "t1", workspace_id: "w1", key: "dev", name: "Dev", version: 3,
    workflow_key: "software_dev", columns: [column("todo", "To do")],
  } as BoardDefinition;
  vi.mocked(api.put).mockReset().mockImplementation(async (_path, body) => {
    const { expected_version: expected, ...fields } = body as BoardDefinition & { expected_version: number };
    if (expected !== stored.version) {
      throw new ApiError("board was modified concurrently", "concurrency_conflict", 409, { current_version: stored.version });
    }
    stored = { ...stored, ...fields, version: expected + 1 };
    return { data: stored };
  });
});

it("keeps the edited board when someone else saved it, and saves again on top", async () => {
  render(<MemoryRouter><BoardDesignerPage /></MemoryRouter>);
  const name = (await screen.findByLabelText("Name", {}, { timeout: 10_000 })) as HTMLInputElement;
  // Someone else renames a column and the board after it was opened here.
  stored = { ...stored, version: 4, name: "Development", description: "Product team", columns: [column("todo", "Next")] };

  fireEvent.change(name, { target: { value: "Dev team" } });
  fireEvent.click(screen.getByRole("button", { name: "Save board" }));
  const dialog = await screen.findByRole("dialog", { name: "Someone else changed this board" });
  const rows = within(dialog).getAllByRole("row").slice(1).map((row) => [...row.children].map((cell) => cell.textContent));
  expect(rows).toEqual([
    ["Name", "Dev", "Development", "Dev team"],
    ["Description", "(empty)", "Product team", "Stays as it is now"],
    ["Column order", "To do", "Next", "Stays as it is now"],
    ["Column todo", "To do; states: todo; WIP: none", "Next; states: todo; WIP: none", "Stays as it is now"],
  ]);
  expect(name.value).toBe("Dev team");
  expect(stored.name).toBe("Development");

  fireEvent.click(within(dialog).getByRole("button", { name: "Save again with my changes" }));
  await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
  expect(stored).toMatchObject({ name: "Dev team", description: "Product team", version: 5 });
  expect(stored.columns[0]?.label).toBe("Next");
});

it("loads the other version on request", async () => {
  render(<MemoryRouter><BoardDesignerPage /></MemoryRouter>);
  const name = (await screen.findByLabelText("Name", {}, { timeout: 10_000 })) as HTMLInputElement;
  stored = { ...stored, version: 4, name: "Development" };
  fireEvent.change(name, { target: { value: "Dev team" } });
  fireEvent.click(screen.getByRole("button", { name: "Save board" }));
  fireEvent.click(await screen.findByRole("button", { name: "Discard my changes and load theirs" }));
  expect(name.value).toBe("Development");
  expect(screen.queryByText("unsaved changes")).toBeNull();
  expect(stored.version).toBe(4);
});
