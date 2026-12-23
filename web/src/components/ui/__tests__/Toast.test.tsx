import { fireEvent, render, screen } from "@testing-library/react";
import { describe, expect, it, vi } from "vitest";
import { Toast } from "../Toast";

describe("Toast", () => {
  it("stays inside narrow viewports and wraps long messages", () => {
    render(<Toast message={"unbroken".repeat(40)} onDismiss={vi.fn()} />);
    const toast = screen.getByRole("status");
    // Anchored on both sides on mobile, right-aligned and capped on sm+.
    expect(toast.className).toContain("left-4");
    expect(toast.className).toContain("right-4");
    expect(toast.className).toContain("sm:left-auto");
    expect(toast.className).toContain("sm:max-w-sm");
    expect(toast.querySelector("span")?.className).toContain("break-words");
  });

  it("announces errors assertively and can be dismissed", () => {
    const onDismiss = vi.fn();
    render(<Toast kind="error" message="Could not save" onDismiss={onDismiss} />);
    const toast = screen.getByRole("alert");
    expect(toast.getAttribute("aria-live")).toBe("assertive");
    fireEvent.click(screen.getByRole("button", { name: "Dismiss notification" }));
    expect(onDismiss).toHaveBeenCalledTimes(1);
  });
});
