import { fireEvent, render, screen } from "@testing-library/react";
import { describe, expect, it, vi } from "vitest";
import { TourOverlay } from "../TourOverlay";

function renderWithTargets(targets: string[]) {
  return render(
    <div>
      {targets.map((target) => (
        <button key={target} type="button" data-tour={target}>
          {target}
        </button>
      ))}
      <TourOverlay open onClose={() => {}} />
    </div>,
  );
}

describe("TourOverlay", () => {
  it("navigates steps forward and back", () => {
    renderWithTargets(["command-palette", "quick-add", "board-navigation", "undo-redo", "shortcut-sheet"]);
    expect(screen.getByText("Tour 1 of 5")).toBeTruthy();
    expect(screen.getByRole("dialog", { name: "Command palette" })).toBeTruthy();

    fireEvent.click(screen.getByRole("button", { name: "Next" }));
    expect(screen.getByRole("dialog", { name: "Quick add" })).toBeTruthy();
    fireEvent.click(screen.getByRole("button", { name: "Back" }));
    expect(screen.getByRole("dialog", { name: "Command palette" })).toBeTruthy();
  });

  it("only includes steps whose anchor exists and finishes on the last one", () => {
    renderWithTargets(["command-palette", "shortcut-sheet"]);
    expect(screen.getByText("Tour 1 of 2")).toBeTruthy();
    fireEvent.click(screen.getByRole("button", { name: "Next" }));
    expect(screen.getByRole("dialog", { name: "Shortcut cheat sheet" })).toBeTruthy();
    expect(screen.getByRole("button", { name: "Done" })).toBeTruthy();
  });

  it("skips without trapping focus", () => {
    const onClose = vi.fn();
    render(
      <div>
        <button type="button" data-tour="command-palette">
          target
        </button>
        <TourOverlay open onClose={onClose} />
      </div>,
    );
    const panel = screen.getByRole("dialog");
    expect(panel.getAttribute("tabindex")).toBe("-1");
    fireEvent.click(screen.getByRole("button", { name: "Skip" }));
    expect(onClose).toHaveBeenCalledTimes(1);
  });

  it("closes when no step has an anchor on the page", () => {
    const onClose = vi.fn();
    render(<TourOverlay open onClose={onClose} />);
    expect(onClose).toHaveBeenCalledTimes(1);
  });
});
