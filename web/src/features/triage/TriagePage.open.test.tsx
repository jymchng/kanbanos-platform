import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { createEvent, fireEvent, render, screen, waitFor } from "@testing-library/react";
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
vi.mock("@/lib/api", async (importOriginal) => ({
  ...(await importOriginal<typeof import("@/lib/api")>()),
  listTriage: vi.fn(),
  getTask: vi.fn(async () => ({})),
}));

import { listTriage } from "@/lib/api";
import TriagePage from "./TriagePage";

function serve(...ids: string[]) {
  const items = ids.map((id, i) => ({
    id, number: i + 1, title: `Card ${id}`, type_key: "task", state_key: "backlog", created_at: "2026-01-01T00:00:00Z",
  }));
  vi.mocked(listTriage).mockResolvedValue(Object.assign(items, { items, total: ids.length, limit: 100, offset: 0 }) as never);
}

async function openPage(query = "") {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  const router = createMemoryRouter([{ path: "/workspaces/:workspaceId/triage", element: <TriagePage /> }], {
    initialEntries: [`/workspaces/w1/triage${query}`],
  });
  render(
    <QueryClientProvider client={client}>
      <RouterProvider router={router} />
    </QueryClientProvider>,
  );
  await screen.findByText("Card b");
  return router;
}

const link = (name = "Card b") => screen.getByRole("link", { name });
const drawer = () => screen.findByRole("dialog", { name: "Task b" });
const closePanel = () => userEvent.click(screen.getByRole("button", { name: "Close panel" }));

describe("opening cards from the triage inbox", () => {
  beforeEach(() => serve("a", "b", "c"));

  it("opens from the keyboard, returns focus to the title and keeps the selection", async () => {
    const router = await openPage();
    screen.getByRole("checkbox", { name: "Select Card b" }).focus();
    await userEvent.keyboard(" ");
    await userEvent.tab();
    expect(document.activeElement).toBe(link());
    await userEvent.keyboard("{Enter}");
    await drawer();
    expect(router.state.location.search).toBe("?task=b");
    await closePanel();
    expect(screen.queryByRole("dialog")).toBeNull();
    expect(router.state.location.search).toBe("");
    expect(document.activeElement).toBe(link());
    expect((screen.getByRole("checkbox", { name: "Select Card b" }) as HTMLInputElement).checked).toBe(true);
    expect(screen.getByText("1 selected")).toBeTruthy();
  });

  it("opens the card its link points at, and leaves modified clicks to the browser", async () => {
    await openPage();
    expect(link().getAttribute("href")).toBe("/workspaces/w1/triage?task=b");
    let handledByPage = true;
    // jsdom cannot open a tab; cancel after React has seen the event.
    window.addEventListener("click", (event) => { handledByPage = event.defaultPrevented; event.preventDefault(); }, { once: true });
    fireEvent(link(), createEvent.click(link(), { ctrlKey: true }));
    expect(handledByPage).toBe(false);
    expect(screen.queryByRole("dialog")).toBeNull();
  });

  it("opens the drawer when the link was opened in a new tab", async () => {
    await openPage("?task=b");
    await drawer();
  });

  it("moves focus to the next card when the card left the inbox", async () => {
    await openPage();
    link().focus();
    await userEvent.keyboard("{Enter}");
    await drawer();
    serve("a", "c");
    await closePanel();
    await waitFor(() => expect(screen.queryByText("Card b")).toBeNull());
    expect(document.activeElement).toBe(link("Card c"));
  });

  it("moves focus to the heading when the inbox is empty", async () => {
    await openPage();
    link().focus();
    await userEvent.keyboard("{Enter}");
    await drawer();
    serve();
    await closePanel();
    await screen.findByText("Inbox zero");
    await waitFor(() => expect(document.activeElement).toBe(screen.getByRole("heading", { name: "Triage inbox" })));
  });
});
