import { useState } from "react";
import { fireEvent, render, screen, waitFor } from "@testing-library/react";
import { describe, expect, it, vi } from "vitest";
import { ShortcutCheatSheet } from "../ShortcutCheatSheet";
import { shortcutsEnabled, useGlobalShortcuts } from "../useGlobalShortcuts";

function DispatchHarness({
  onQuickAdd,
  onShortcutSheet,
  onToggleTheme = () => {},
  onToggleFilters,
}: {
  onQuickAdd: () => void;
  onShortcutSheet: () => void;
  onToggleTheme?: () => void;
  onToggleFilters?: () => void;
}) {
  useGlobalShortcuts({ onQuickAdd, onShortcutSheet, onToggleTheme, onToggleFilters });
  return (
    <div>
      <input aria-label="Title" />
      <button type="button">Surface</button>
    </div>
  );
}

function SheetHarness() {
  const [open, setOpen] = useState(false);
  useGlobalShortcuts({
    onQuickAdd: () => {},
    onShortcutSheet: () => setOpen(true),
    onToggleTheme: () => {},
    enabled: !open,
  });
  return (
    <>
      <button type="button">Opener</button>
      <ShortcutCheatSheet open={open} onClose={() => setOpen(false)} />
    </>
  );
}

describe("shortcutsEnabled", () => {
  it("is off while any overlay is open", () => {
    expect(shortcutsEnabled([])).toBe(true);
    expect(shortcutsEnabled([false, false])).toBe(true);
    expect(shortcutsEnabled([false, true, false])).toBe(false);
  });
});

describe("global shortcuts", () => {
  it("dispatches c and ? from anywhere that is not a text field", () => {
    const onQuickAdd = vi.fn();
    const onShortcutSheet = vi.fn();
    const onToggleTheme = vi.fn();
    const onToggleFilters = vi.fn();
    render(
      <DispatchHarness
        onQuickAdd={onQuickAdd}
        onShortcutSheet={onShortcutSheet}
        onToggleTheme={onToggleTheme}
        onToggleFilters={onToggleFilters}
      />,
    );

    fireEvent.keyDown(window, { key: "c" });
    expect(onQuickAdd).toHaveBeenCalledTimes(1);

    fireEvent.keyDown(window, { key: "?" });
    expect(onShortcutSheet).toHaveBeenCalledTimes(1);

    fireEvent.keyDown(window, { key: "T" });
    expect(onToggleTheme).toHaveBeenCalledTimes(1);

    fireEvent.keyDown(window, { key: "f" });
    expect(onToggleFilters).toHaveBeenCalledTimes(1);

    // Modified keys belong to the browser or a page-level handler.
    fireEvent.keyDown(window, { key: "c", ctrlKey: true });
    fireEvent.keyDown(window, { key: "c", metaKey: true });
    expect(onQuickAdd).toHaveBeenCalledTimes(1);

    // Typing in a field must not trigger the shortcuts.
    fireEvent.keyDown(screen.getByLabelText("Title"), { key: "c" });
    fireEvent.keyDown(screen.getByLabelText("Title"), { key: "?" });
    fireEvent.keyDown(screen.getByLabelText("Title"), { key: "T" });
    fireEvent.keyDown(screen.getByLabelText("Title"), { key: "f" });
    expect(onQuickAdd).toHaveBeenCalledTimes(1);
    expect(onShortcutSheet).toHaveBeenCalledTimes(1);
    expect(onToggleTheme).toHaveBeenCalledTimes(1);
    expect(onToggleFilters).toHaveBeenCalledTimes(1);
  });

  it("does nothing when disabled", () => {
    const onQuickAdd = vi.fn();
    const onShortcutSheet = vi.fn();
    function DisabledHarness() {
      useGlobalShortcuts({ onQuickAdd, onShortcutSheet, onToggleTheme: vi.fn(), enabled: false });
      return <button type="button">Surface</button>;
    }
    render(<DisabledHarness />);
    fireEvent.keyDown(window, { key: "c" });
    fireEvent.keyDown(window, { key: "?" });
    expect(onQuickAdd).not.toHaveBeenCalled();
    expect(onShortcutSheet).not.toHaveBeenCalled();
  });

  it("opens the grouped cheat sheet, focuses it and restores focus on close", async () => {
    render(<SheetHarness />);
    const opener = screen.getByRole("button", { name: "Opener" });
    opener.focus();
    expect(document.activeElement).toBe(opener);

    fireEvent.keyDown(window, { key: "?" });

    await screen.findByRole("dialog", { name: "Keyboard shortcuts" });
    for (const group of ["Global", "Board", "Review queue", "Task drawer", "Command palette"]) {
      expect(screen.getByRole("heading", { name: group })).toBeTruthy();
    }
    const close = screen.getByRole("button", { name: "Close" });
    await waitFor(() => expect(document.activeElement).toBe(close));

    fireEvent.keyDown(window, { key: "Escape" });
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
    expect(document.activeElement).toBe(opener);
  });
});
