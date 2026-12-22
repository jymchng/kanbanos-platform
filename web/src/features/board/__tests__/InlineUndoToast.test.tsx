import { fireEvent, render, screen } from "@testing-library/react";
import { describe, expect, it, vi } from "vitest";
import { InlineUndoToast } from "../InlineUndoToast";

const offer = {
  id: 1,
  cardId: "task-a",
  number: 7,
  fields: ["title"] as const,
  previous: { title: "Old" },
  applied: { title: "New" },
  version: 4,
  expiresAt: Date.now() + 10_000,
};

describe("InlineUndoToast", () => {
  it("offers undo for the edited fields", () => {
    const onUndo = vi.fn();
    render(
      <InlineUndoToast offer={{ ...offer, fields: ["title"] }} pending={false} outcome={null} onUndo={onUndo} onDismiss={() => {}} />,
    );
    expect(screen.getByText("Edited #7: title.")).toBeTruthy();
    fireEvent.click(screen.getByRole("button", { name: "Undo" }));
    expect(onUndo).toHaveBeenCalledTimes(1);
  });

  it("lists restored fields and conflicts", () => {
    render(
      <InlineUndoToast
        offer={null}
        pending={false}
        outcome={{
          ok: false,
          reversed: ["due_date"],
          conflicts: [{ field: "priority", reason: "changed since the edit" }],
        }}
        onUndo={() => {}}
        onDismiss={() => {}}
      />,
    );
    expect(screen.getByText(/1 field restored/)).toBeTruthy();
    expect(screen.getByText(/priority/)).toBeTruthy();
    expect(screen.getByText(/changed since the edit/)).toBeTruthy();
  });
});
