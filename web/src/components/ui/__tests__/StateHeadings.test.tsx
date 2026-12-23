import { render, screen } from "@testing-library/react";
import { describe, expect, it, vi } from "vitest";
import { EmptyState } from "../EmptyState";
import { ErrorState } from "../ErrorState";

describe("state messages are headings", () => {
  it("exposes the empty-state title as a second-level heading", () => {
    render(<EmptyState title="No boards yet" description="Create one." />);
    expect(screen.getByRole("heading", { level: 2, name: "No boards yet" })).toBeTruthy();
  });

  it("exposes the error title as a heading inside the alert", () => {
    render(<ErrorState title="Could not load boards" onRetry={vi.fn()} />);
    const alert = screen.getByRole("alert");
    expect(alert.querySelector("h2")?.textContent).toBe("Could not load boards");
  });
});
