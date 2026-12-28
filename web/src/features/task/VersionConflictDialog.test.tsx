import { render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import type { ComponentProps } from "react";
import { describe, expect, it, vi } from "vitest";
import type { VersionConflictDetails } from "@/lib/api";
import { VersionConflictDialog } from "./VersionConflictDialog";

const details: VersionConflictDetails = {
  expected_version: 3,
  current_version: 5,
  actor: { id: "u2", type: "human" },
  timestamp: "2026-01-02T03:04:05Z",
  winning_event: "task.updated",
  winning_fields: ["title"],
  field_diff: {
    title: { submitted: "Mine", current: "Theirs" },
    priority: { submitted: "high", current: "low" },
  },
};

function renderDialog(overrides: Partial<ComponentProps<typeof VersionConflictDialog>> = {}) {
  const props = {
    open: true,
    details,
    nameOf: () => "Bob Builder",
    cardLabel: "#7 Drawer",
    onReload: vi.fn(),
    onReapply: vi.fn(),
    onClose: vi.fn(),
    ...overrides,
  };
  render(<VersionConflictDialog {...props} />);
  return props;
}

describe("VersionConflictDialog", () => {
  it("shows the version, actor and per-field diff", () => {
    renderDialog();
    expect(screen.getByRole("dialog")).toBeTruthy();
    expect(screen.getByText("3")).toBeTruthy();
    expect(screen.getByText("5")).toBeTruthy();
    expect(screen.getByText("Bob Builder")).toBeTruthy();
    expect(screen.getByText("Mine")).toBeTruthy();
    expect(screen.getByText("Theirs")).toBeTruthy();
    expect(screen.getByText("priority")).toBeTruthy();
  });

  it("calls reload, re-apply and close from their buttons", async () => {
    const user = userEvent.setup();
    const props = renderDialog();
    await user.click(screen.getByRole("button", { name: "Reload latest" }));
    await user.click(screen.getByRole("button", { name: "Re-apply my edit" }));
    await user.click(screen.getByRole("button", { name: "Keep editing" }));
    expect(props.onReload).toHaveBeenCalledTimes(1);
    expect(props.onReapply).toHaveBeenCalledTimes(1);
    expect(props.onClose).toHaveBeenCalledTimes(1);
  });

  it("explains a conflict without a field diff and disables actions while pending", () => {
    renderDialog({ details: null, pending: true });
    expect(screen.getByText(/did not return a field diff/i)).toBeTruthy();
    for (const name of ["Reload latest", /Re-appl/, "Keep editing"]) {
      expect((screen.getByRole("button", { name }) as HTMLButtonElement).disabled).toBe(true);
    }
  });
});
