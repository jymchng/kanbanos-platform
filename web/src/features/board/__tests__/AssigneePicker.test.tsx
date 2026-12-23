import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { beforeEach, describe, expect, it, vi } from "vitest";
import type { CursorPage, Identity } from "@/lib/api";

vi.mock("@/lib/api", async (importOriginal) => {
  const actual = await importOriginal<typeof import("@/lib/api")>();
  return { ...actual, searchIdentities: vi.fn() };
});

import { searchIdentities } from "@/lib/api";
import { AssigneePicker, AssigneeSearchStatus } from "../AssigneePicker";

const identity = (id: string, name: string): Identity => ({
  id,
  tenant_id: "t1",
  type: "human",
  username: id,
  display_name: name,
  status: "active",
  created_at: "2026-01-01T00:00:00Z",
  updated_at: "2026-01-01T00:00:00Z",
});

const page = (items: Identity[], nextCursor: string | null = null): CursorPage<Identity> => ({
  items,
  nextCursor,
  hasMore: nextCursor !== null,
  limit: 20,
});

function renderPicker(open: boolean, onToggle = vi.fn()) {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  const ui = (isOpen: boolean) => (
    <QueryClientProvider client={client}>
      <AssigneePicker open={isOpen} selectedIds={[]} onToggle={onToggle} />
    </QueryClientProvider>
  );
  const view = render(ui(open));
  return { ...view, onToggle, rerenderOpen: (isOpen: boolean) => view.rerender(ui(isOpen)) };
}

describe("AssigneePicker", () => {
  beforeEach(() => vi.mocked(searchIdentities).mockReset());

  it("does not fetch while closed", async () => {
    renderPicker(false);
    await new Promise((resolve) => setTimeout(resolve, 50));
    expect(searchIdentities).not.toHaveBeenCalled();
  });

  it("fetches the first page when opened and searches by name", async () => {
    vi.mocked(searchIdentities).mockResolvedValue(page([identity("i1", "Grace Hopper")]));
    const { rerenderOpen, onToggle } = renderPicker(false);

    rerenderOpen(true);
    await waitFor(() =>
      expect(searchIdentities).toHaveBeenCalledWith(expect.objectContaining({ q: undefined, limit: 20 }), expect.anything()),
    );
    const result = await screen.findByRole("button", { name: "Grace Hopper" });
    await userEvent.click(result);
    expect(onToggle).toHaveBeenCalledWith("i1");

    await userEvent.type(screen.getByLabelText("Search assignees"), "grace");
    await waitFor(() =>
      expect(searchIdentities).toHaveBeenCalledWith(expect.objectContaining({ q: "grace", limit: 20 }), expect.anything()),
    );
  });

  it("moves through results with the keyboard", async () => {
    vi.mocked(searchIdentities).mockResolvedValue(
      page([identity("i1", "Grace Hopper"), identity("i2", "Ada Lovelace")]),
    );
    const { onToggle } = renderPicker(true);
    await screen.findByRole("button", { name: "Grace Hopper" });

    screen.getByLabelText("Search assignees").focus();
    await userEvent.keyboard("{ArrowDown}");
    expect(document.activeElement).toBe(screen.getByRole("button", { name: "Grace Hopper" }));
    await userEvent.keyboard("{ArrowDown}");
    expect(document.activeElement).toBe(screen.getByRole("button", { name: "Ada Lovelace" }));
    await userEvent.keyboard("{ArrowUp}");
    expect(document.activeElement).toBe(screen.getByRole("button", { name: "Grace Hopper" }));
    await userEvent.keyboard("{End}");
    expect(document.activeElement).toBe(screen.getByRole("button", { name: "Ada Lovelace" }));
    await userEvent.keyboard("{Home}");
    expect(document.activeElement).toBe(screen.getByRole("button", { name: "Grace Hopper" }));
    await userEvent.keyboard("{Enter}");
    expect(onToggle).toHaveBeenCalledWith("i1");
  });

  it("shows an error state instead of an empty result", async () => {
    const onRetry = vi.fn();
    render(<AssigneeSearchStatus error pending={false} count={0} onRetry={onRetry} />);

    expect(screen.getByText("Could not search members.")).toBeTruthy();
    expect(screen.queryByText("No members found")).toBeNull();
    await userEvent.click(screen.getByRole("button", { name: "Retry" }));
    expect(onRetry).toHaveBeenCalled();
  });

  it("resets the debounced search when closed", async () => {
    vi.mocked(searchIdentities).mockResolvedValue(page([identity("i1", "Grace Hopper")]));
    const { rerenderOpen } = renderPicker(true);
    await waitFor(() => expect(searchIdentities).toHaveBeenCalled());
    await userEvent.type(screen.getByLabelText("Search assignees"), "grace");
    await waitFor(() =>
      expect(searchIdentities).toHaveBeenCalledWith(expect.objectContaining({ q: "grace" }), expect.anything()),
    );

    const before = vi.mocked(searchIdentities).mock.calls.length;
    rerenderOpen(false);
    rerenderOpen(true);

    await waitFor(() => {
      expect(vi.mocked(searchIdentities).mock.calls.length).toBeGreaterThan(before);
      expect(vi.mocked(searchIdentities).mock.calls.at(-1)?.[0]).toMatchObject({ q: undefined });
    });
    expect((screen.getByLabelText("Search assignees") as HTMLInputElement).value).toBe("");
  });

  it("loads the next cursor page on demand", async () => {
    vi.mocked(searchIdentities)
      .mockResolvedValueOnce(page([identity("i1", "Ada Agent")], "cursor-2"))
      .mockResolvedValueOnce(page([identity("i2", "Alan Turing")]));
    renderPicker(true);

    await screen.findByRole("button", { name: "Ada Agent" });
    await userEvent.click(screen.getByRole("button", { name: "Load more" }));
    await screen.findByRole("button", { name: "Alan Turing" });
    expect(searchIdentities).toHaveBeenLastCalledWith(expect.objectContaining({ cursor: "cursor-2" }), expect.anything());
  });
});
