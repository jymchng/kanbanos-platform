import type { ComponentProps } from "react";
import { render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { describe, expect, it, vi } from "vitest";
import { RevertTaskDialog } from "./RevertTaskDialog";

function renderDialog(overrides: Partial<ComponentProps<typeof RevertTaskDialog>> = {}) {
  const onConfirm = vi.fn();
  const onClose = vi.fn();
  render(
    <RevertTaskDialog
      open
      cardLabel="#7 Fix login"
      fromState="review"
      toState="implementation"
      expectedVersion={4}
      onClose={onClose}
      onConfirm={onConfirm}
      {...overrides}
    />,
  );
  return { onConfirm, onClose };
}

describe("RevertTaskDialog", () => {
  it("requires a reason and submits it trimmed with the shown target", async () => {
    const user = userEvent.setup();
    const { onConfirm } = renderDialog();

    expect(screen.getByText(/Expected card version: 4/)).toBeTruthy();
    const submit = screen.getByRole("button", { name: "Revert to implementation" }) as HTMLButtonElement;
    expect(submit.disabled).toBe(true);

    await user.type(screen.getByLabelText("Revert reason"), "  wrong column  ");
    expect(submit.disabled).toBe(false);
    await user.click(submit);
    expect(onConfirm).toHaveBeenCalledWith("wrong column");
  });

  it("shows a server conflict and keeps the dialog open", () => {
    renderDialog({ error: "task was modified concurrently", pending: true });
    expect(screen.getByText("task was modified concurrently")).toBeTruthy();
    expect((screen.getByRole("button", { name: "Reverting..." }) as HTMLButtonElement).disabled).toBe(true);
  });
});
