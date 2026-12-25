import { fireEvent, render, screen } from "@testing-library/react";
import { describe, expect, it, vi } from "vitest";
import { BulkActionBar } from "../BulkActionBar";

describe("BulkActionBar", () => {
  it("shows per-card outcomes and dispatches the chosen action", () => {
    const onMove = vi.fn();
    render(
      <BulkActionBar
        selectedCount={2}
        stateOptions={[{ key: "review", label: "Review" }]}
        assigneeOptions={[]}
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
      assigneeOptions: [],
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
