import { fireEvent, render, screen } from "@testing-library/react";
import { describe, expect, it } from "vitest";
import { ToastProvider, useToast } from "../Toast";

function Probe({ variant }: { variant: "error" | "info" | "success" }) {
  const push = useToast();
  return (
    <button type="button" onClick={() => push({ title: `${variant} toast`, description: "detail", variant })}>
      push
    </button>
  );
}

describe("ToastProvider", () => {
  it("announces errors assertively", () => {
    render(
      <ToastProvider>
        <Probe variant="error" />
      </ToastProvider>,
    );
    fireEvent.click(screen.getByRole("button", { name: "push" }));
    const toast = screen.getByRole("alert");
    expect(toast.textContent).toContain("error toast");
    expect(toast.getAttribute("aria-live")).toBe("assertive");
  });

  it.each(["info", "success"] as const)("keeps %s toasts polite", (variant) => {
    render(
      <ToastProvider>
        <Probe variant={variant} />
      </ToastProvider>,
    );
    fireEvent.click(screen.getByRole("button", { name: "push" }));
    const toast = screen.getByRole("status");
    expect(toast.getAttribute("aria-live")).toBe("polite");
  });

  it("dismisses a toast from its close button", () => {
    render(
      <ToastProvider>
        <Probe variant="info" />
      </ToastProvider>,
    );
    fireEvent.click(screen.getByRole("button", { name: "push" }));
    fireEvent.click(screen.getByRole("button", { name: "Dismiss notification" }));
    expect(screen.queryByText("info toast")).toBeNull();
  });
});
