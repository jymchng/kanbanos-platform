import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { fireEvent, render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { describe, expect, it, vi } from "vitest";
import * as api from "@/lib/api";
import { BulkActionBar } from "../BulkActionBar";

describe("BulkActionBar", () => {
  it("assigns a member found by search, who needs no card on this board yet", async () => {
    const user = userEvent.setup();
    const search = vi.spyOn(api, "searchIdentities").mockImplementation(async ({ q } = {}) => ({
      items: q === "car" ? [{ id: "carol", display_name: "Carol" } as api.Identity] : [],
      nextCursor: null,
      hasMore: false,
      limit: 20,
    }));
    const onAssign = vi.fn();
    const noop = () => {};
    render(
      <QueryClientProvider client={new QueryClient()}>
        <BulkActionBar
          selectedCount={1} stateOptions={[]} pending={false} outcomes={[]}
          onMove={noop} onAssign={onAssign} onTag={noop} onArchive={noop} onCancel={noop} onClear={noop}
        />
      </QueryClientProvider>,
    );

    const assign = screen.getByRole("button", { name: "Assign to…" });
    await user.click(assign);
    await user.type(screen.getByLabelText("Search assignees"), "car");
    await user.click(await screen.findByRole("button", { name: "Carol" }));

    expect(onAssign).toHaveBeenCalledWith(["carol"]);
    expect(screen.queryByLabelText("Search assignees")).toBeNull();
    expect(document.activeElement).toBe(assign);
    search.mockRestore();
  });

  it("shows per-card outcomes and dispatches the chosen action", () => {
    const onMove = vi.fn();
    render(
      <BulkActionBar
        selectedCount={2}
        stateOptions={[{ key: "review", label: "Review" }]}
        pending={false}
        outcomes={[
          { cardId: "1", number: 1, title: "One", ok: true },
          { cardId: "2", number: 2, title: "Two", ok: false, error: "boom" },
        ]}
        onMove={onMove}
        onAssign={() => {}}
        onTag={() => {}}
        onArchive={() => {}}
        onCancel={() => {}}
        onClear={() => {}}
      />,
    );

    expect(screen.getByText("1 succeeded · 1 failed")).toBeTruthy();
    expect(screen.getByText("boom")).toBeTruthy();

    fireEvent.change(screen.getByLabelText("Move selected cards to state"), { target: { value: "review" } });
    fireEvent.click(screen.getByRole("button", { name: "Move" }));
    expect(onMove).toHaveBeenCalledWith("review");
  });

  it("explains when the caller's roles do not include archiving", () => {
    const props = {
      selectedCount: 1,
      stateOptions: [],
      pending: false,
      outcomes: [],
      onMove: () => {},
      onAssign: () => {},
      onTag: () => {},
      onArchive: () => {},
      onCancel: () => {},
      onClear: () => {},
    };
    const { rerender } = render(<BulkActionBar {...props} archiveNotGranted />);
    const button = screen.getByRole("button", { name: "Archive" });
    const note = screen.getByText("Your role does not include archiving");
    expect(button.getAttribute("aria-describedby")).toBe(note.id);

    rerender(<BulkActionBar {...props} />);
    expect(screen.queryByText("Your role does not include archiving")).toBeNull();
  });
});
