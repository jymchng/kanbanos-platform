import { act, fireEvent, render, screen } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { Toast } from "../Toast";

beforeEach(() => vi.useFakeTimers());
afterEach(() => vi.useRealTimers());

describe("Toast", () => {
  it("pauses while hovered and resumes with the remaining time", () => {
    const onDismiss = vi.fn();
    render(<Toast message="Saved" durationMs={1000} onDismiss={onDismiss} />);
    const toast = screen.getByRole("status");

    act(() => vi.advanceTimersByTime(600));
    fireEvent.mouseEnter(toast);
    act(() => vi.advanceTimersByTime(5000));
    expect(onDismiss).not.toHaveBeenCalled();

    fireEvent.mouseLeave(toast);
    act(() => vi.advanceTimersByTime(399));
    expect(onDismiss).not.toHaveBeenCalled();
    act(() => vi.advanceTimersByTime(1));
    expect(onDismiss).toHaveBeenCalledTimes(1);
  });

  it("pauses while the dismiss button is focused", () => {
    const onDismiss = vi.fn();
    render(<Toast message="Saved" durationMs={1000} onDismiss={onDismiss} />);

    fireEvent.focus(screen.getByRole("button", { name: "Dismiss notification" }));
    act(() => vi.advanceTimersByTime(5000));
    expect(onDismiss).not.toHaveBeenCalled();

    fireEvent.blur(screen.getByRole("button", { name: "Dismiss notification" }));
    act(() => vi.advanceTimersByTime(1000));
    expect(onDismiss).toHaveBeenCalledTimes(1);
  });
});

describe("Toast layout and roles", () => {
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
