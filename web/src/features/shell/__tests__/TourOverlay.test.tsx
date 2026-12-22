import { fireEvent, render, screen, waitFor } from "@testing-library/react";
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

  it("announces each step and describes the panel with its body", async () => {
    renderWithTargets(["command-palette", "quick-add"]);
    const dialog = await screen.findByRole("dialog", { name: "Command palette" });
    expect(await screen.findByText(/Step 1 of 2: Command palette/)).toBeTruthy();
    const bodyId = dialog.getAttribute("aria-describedby");
    expect(bodyId).toBeTruthy();
    expect(document.getElementById(bodyId as string)?.textContent).toContain("Press ⌘K");

    fireEvent.click(screen.getByRole("button", { name: "Next" }));
    expect(await screen.findByText(/Step 2 of 2: Quick add/)).toBeTruthy();
  });

  it("restores focus to the opener when closed", async () => {
    function Harness({ open }: { open: boolean }) {
      return (
        <div>
          <button type="button">Opener</button>
          <button type="button" data-tour="command-palette">
            target
          </button>
          {open ? <TourOverlay open onClose={() => {}} /> : null}
        </div>
      );
    }
    const { rerender } = render(<Harness open={false} />);
    const opener = screen.getByRole("button", { name: "Opener" });
    opener.focus();
    rerender(<Harness open />);
    const dialog = await screen.findByRole("dialog");
    await waitFor(() => expect(document.activeElement).toBe(dialog));
    rerender(<Harness open={false} />);
    await waitFor(() => expect(document.activeElement).toBe(opener));
  });

  it("closes on Escape and from the close button", async () => {
    const onClose = vi.fn();
    render(
      <div>
        <button type="button" data-tour="command-palette">
          target
        </button>
        <TourOverlay open onClose={onClose} />
      </div>,
    );
    await screen.findByRole("dialog");
    fireEvent.keyDown(window, { key: "Escape" });
    expect(onClose).toHaveBeenCalledTimes(1);
    fireEvent.click(screen.getByRole("button", { name: "Close tour" }));
    expect(onClose).toHaveBeenCalledTimes(2);
  });

  it("drops the highlight transition when reduced motion is requested", async () => {
    const stub = (matches: boolean) =>
      vi.stubGlobal(
        "matchMedia",
        vi.fn().mockImplementation((query: string) => ({
          matches,
          media: query,
          addEventListener: vi.fn(),
          removeEventListener: vi.fn(),
        })),
      );
    try {
      stub(true);
      const reduced = renderWithTargets(["command-palette"]);
      const highlight = await screen.findByTestId("tour-highlight");
      expect(highlight.style.transition).toBe("");
      reduced.unmount();

      stub(false);
      renderWithTargets(["command-palette"]);
      await waitFor(() =>
        expect(screen.getByTestId("tour-highlight").style.transition).toContain("top 200ms"),
      );
    } finally {
      vi.unstubAllGlobals();
    }
  });

  it("closes when no step has an anchor on the page", () => {
    const onClose = vi.fn();
    render(<TourOverlay open onClose={onClose} />);
    expect(onClose).toHaveBeenCalledTimes(1);
  });
});
