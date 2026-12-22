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
});
