import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { fireEvent, render, screen, waitFor } from "@testing-library/react";
import { beforeEach, describe, expect, it, vi } from "vitest";
import type { Page } from "@/lib/api";
import { CreateBoardDialog } from "../CreateBoardDialog";
import { CreateTaskDialog } from "../CreateTaskDialog";

const mocks = vi.hoisted(() => ({
  listWorkflows: vi.fn(),
  listTaskTypes: vi.fn(),
  listCardTemplates: vi.fn(),
  listBoards: vi.fn(),
  searchHierarchy: vi.fn(),
  createBoard: vi.fn(),
  createTask: vi.fn(),
}));

vi.mock("@/lib/api", async (importOriginal) => {
  const actual = await importOriginal<typeof import("@/lib/api")>();
  return { ...actual, ...mocks };
});

function page<T>(items: T[]): Page<T> {
  return Object.assign(items, { total: items.length, items, limit: 50, offset: 0 });
}

function renderWithClient(node: React.ReactNode) {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  return render(<QueryClientProvider client={client}>{node}</QueryClientProvider>);
}

describe("create dialogs announce validation errors", () => {
  beforeEach(() => {
    mocks.listWorkflows.mockReset().mockResolvedValue(page([]));
    mocks.listTaskTypes.mockReset().mockResolvedValue(page([{ key: "task", name: "Task", workflow_key: "software_dev", attribute_schema: [] }]));
    mocks.listCardTemplates.mockReset().mockResolvedValue([]);
    mocks.listBoards.mockReset().mockResolvedValue(page([]));
    mocks.searchHierarchy.mockReset().mockResolvedValue(page([]));
    mocks.createBoard.mockReset();
    mocks.createTask.mockReset();
  });

  it("CreateTaskDialog marks the title invalid, describes it with the alert and focuses it", async () => {
    renderWithClient(<CreateTaskDialog open workspaceId="w1" onClose={() => {}} />);
    await waitFor(() => expect(mocks.listTaskTypes).toHaveBeenCalled());

    fireEvent.click(screen.getByRole("button", { name: "Create task" }));

    const alert = await screen.findByRole("alert");
    const title = screen.getByPlaceholderText("Short summary");
    expect(alert.textContent).toContain("Title is required");
    expect(title.getAttribute("aria-invalid")).toBe("true");
    expect(title.getAttribute("aria-describedby")).toBe(alert.id);
    expect(document.activeElement).toBe(title);
  });

  it("CreateBoardDialog associates field errors without polluting the accessible name", async () => {
    renderWithClient(<CreateBoardDialog workspaceId="w1" onClose={() => {}} onCreated={() => {}} />);
    await waitFor(() => expect(mocks.listWorkflows).toHaveBeenCalled());

    const submit = screen.getByRole("button", { name: "Create board" });
    submit.focus();
    expect(document.activeElement).toBe(submit);
    fireEvent.click(submit);

    const alerts = await screen.findAllByRole("alert");
    const nameAlert = alerts.find((node) => node.textContent?.includes("Name is required"));
    expect(nameAlert).toBeTruthy();
    const name = screen.getByLabelText("Name");
    expect(name.getAttribute("aria-invalid")).toBe("true");
    expect(name.getAttribute("aria-describedby")).toBe(nameAlert?.id);
    expect(document.activeElement).toBe(name);
  });
});
