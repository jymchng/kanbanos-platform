import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { render, screen, waitFor } from "@testing-library/react";
import { describe, expect, it, vi } from "vitest";
import { ToastProvider } from "@/components/feedback/Toast";
import { CreateTaskDialog } from "../CreateTaskDialog";

vi.mock("@/lib/api", async (importOriginal) => {
  const actual = await importOriginal<typeof import("@/lib/api")>();
  const page = <T,>(items: T[]) => Object.assign(items, { total: items.length, items, limit: 50, offset: 0 });
  return {
    ...actual,
    listTaskTypes: vi.fn(async () => page([{ key: "task", name: "Task", workflow_key: "software_dev", attribute_schema: [] }])),
    listCardTemplates: vi.fn(async () => []),
    listBoards: vi.fn(async () => page([])),
    searchHierarchy: vi.fn(async () => page([])),
  };
});

describe("CreateTaskDialog focus management", () => {
  it("returns focus to the opener when it unmounts", async () => {
    const opener = document.createElement("button");
    opener.textContent = "Open";
    document.body.append(opener);
    opener.focus();

    const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
    const view = render(
      <QueryClientProvider client={client}>
        <ToastProvider>
          <CreateTaskDialog open onClose={() => {}} workspaceId="w1" />
        </ToastProvider>
      </QueryClientProvider>,
    );

    const title = screen.getByPlaceholderText("Short summary");
    await waitFor(() => expect(document.activeElement).toBe(title));
    view.unmount();
    expect(document.activeElement).toBe(opener);
    opener.remove();
  });
});
