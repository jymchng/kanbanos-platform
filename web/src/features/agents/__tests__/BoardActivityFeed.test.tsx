import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { beforeEach, describe, expect, it, vi } from "vitest";
import type { BoardActivityEntry, BoardDefinition, Page } from "@/lib/api";

vi.mock("@/lib/api", async (importOriginal) => {
  const actual = await importOriginal<typeof import("@/lib/api")>();
  return { ...actual, listBoardActivity: vi.fn() };
});

import { listBoardActivity } from "@/lib/api";
import { BoardActivityFeed } from "../BoardActivityFeed";

const entry = (id: string, summary: string): BoardActivityEntry => ({
  id,
  kind: "comment",
  action: "comment.created",
  summary,
  occurred_at: "2026-12-01T10:00:00Z",
});

const feedPage = (items: BoardActivityEntry[], total: number): Page<BoardActivityEntry> =>
  Object.assign(items, { total, items, limit: 50, offset: 0 });

const boards = [{ id: "b1", name: "Board 1" }] as BoardDefinition[];

function renderFeed() {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  return render(
    <QueryClientProvider client={client}>
      <BoardActivityFeed
        boards={boards}
        boardsLoading={false}
        boardId="b1"
        onBoardChange={() => {}}
        onOpenTask={() => {}}
      />
    </QueryClientProvider>,
  );
}

describe("BoardActivityFeed", () => {
  beforeEach(() => vi.mocked(listBoardActivity).mockReset());

  it("shows the no-activity empty state", async () => {
    vi.mocked(listBoardActivity).mockResolvedValue(feedPage([], 0));
    renderFeed();
    expect(await screen.findByText("No activity yet")).toBeTruthy();
  });

  it("wraps its toolbar and sizes the board select in rem for 200% text", async () => {
    vi.mocked(listBoardActivity).mockResolvedValue(feedPage([], 0));
    renderFeed();
    const select = await screen.findByLabelText("Board");
    expect(select.className).toContain("w-48");
    expect(select.className).not.toMatch(/max-w-\[\d+px\]/);
    expect(select.parentElement?.parentElement?.className).toContain("flex-wrap");
  });

  it("searches loaded pages and can load older matching entries", async () => {
    vi.mocked(listBoardActivity).mockImplementation(async (_boardId, params = {}) =>
      (params.offset ?? 0) === 0
        ? feedPage([entry("1", "First entry")], 2)
        : feedPage([entry("2", "Second entry")], 2),
    );
    renderFeed();

    expect(await screen.findByText("First entry")).toBeTruthy();
    await userEvent.type(screen.getByLabelText("Search activity"), "second");

    expect(await screen.findByText("No entries match this search")).toBeTruthy();
    // The empty state and the footer both offer the next page; use the former.
    const [emptyStateLoadOlder] = screen.getAllByRole("button", { name: "Load older" });
    await userEvent.click(emptyStateLoadOlder);

    expect(await screen.findByText("Second entry")).toBeTruthy();
    expect(screen.queryByText("First entry")).toBeNull();
    expect(listBoardActivity).toHaveBeenLastCalledWith("b1", { limit: 50, offset: 1 });
  });
});
