import { fireEvent, render, screen } from "@testing-library/react";
import { describe, expect, it, vi } from "vitest";
import { BulkUndoToast } from "../BulkUndoToast";

const step = { kind: "archive" as const, cardId: "1", number: 1, title: "One" };

describe("BulkUndoToast", () => {
  it("offers one undo for the successful subset", () => {
    const onUndo = vi.fn();
    render(
      <BulkUndoToast
        offer={{ id: 1, steps: [step], expiresAt: Date.now() + 10_000 }}
        pending={false}
        outcomes={[]}
        onUndo={onUndo}
        onDismiss={() => {}}
      />,
    );
    expect(screen.getByText("Bulk action applied to 1 card.")).toBeTruthy();
    fireEvent.click(screen.getByRole("button", { name: "Undo" }));
    expect(onUndo).toHaveBeenCalledTimes(1);
  });

  it("shows per-card undo conflicts", () => {
    render(
      <BulkUndoToast
        offer={null}
        pending={false}
        outcomes={[
          { cardId: "1", number: 1, title: "One", kind: "assign", ok: true },
          { cardId: "2", number: 2, title: "Two", kind: "assign", ok: false, error: "concurrency_conflict" },
        ]}
        onUndo={() => {}}
        onDismiss={() => {}}
      />,
    );
    expect(screen.getByText("1 undone · 1 failed")).toBeTruthy();
    expect(screen.getByText("concurrency_conflict")).toBeTruthy();
  });
});
