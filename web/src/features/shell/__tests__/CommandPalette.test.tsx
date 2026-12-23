import { useState } from "react";
import { act, fireEvent, render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { describe, expect, it, vi } from "vitest";
import { CommandPalette, useCommandPaletteHotkey } from "../CommandPalette";
import type { CommandItem } from "../commandPalette";

function buildItems(runs: Record<string, () => void> = {}): CommandItem[] {
  return [
    {
      id: "dashboard",
      label: "Dashboard",
      group: "Go to",
      keywords: ["home"],
      run: runs.dashboard ?? (() => {}),
    },
    {
      id: "settings",
      label: "Settings",
      group: "Go to",
      keywords: ["preferences"],
      run: runs.settings ?? (() => {}),
    },
    {
      id: "new-task",
      label: "New Task",
      group: "Actions",
      keywords: ["create"],
      run: runs.newTask ?? (() => {}),
    },
  ];
}

/** Mirrors how AppShell wires the global shortcut to the palette. */
function Harness({ items }: { items: CommandItem[] }) {
  const [open, setOpen] = useState(false);
  useCommandPaletteHotkey(() => setOpen(true));
  return (
    <div>
      <button type="button">Opener</button>
      <CommandPalette open={open} onClose={() => setOpen(false)} items={items} />
    </div>
  );
}

describe("CommandPalette", () => {
  it("opens from the Cmd/Ctrl+K shortcut", () => {
    render(<Harness items={buildItems()} />);

    fireEvent.keyDown(window, { key: "k", ctrlKey: true });

    expect(screen.getByRole("combobox", { name: "Command search" })).toBeTruthy();
    expect(screen.getByRole("listbox", { name: "Commands" })).toBeTruthy();
  });

  it("filters commands with fuzzy search", async () => {
    const user = userEvent.setup();
    render(<Harness items={buildItems()} />);
    fireEvent.keyDown(window, { key: "k", metaKey: true });

    const input = screen.getByRole("combobox", { name: "Command search" });
    await user.type(input, "sett");

    expect(screen.getByRole("option", { name: /Settings/ })).toBeTruthy();
    expect(screen.queryByRole("option", { name: /Dashboard/ })).toBeNull();
    expect(screen.queryByRole("option", { name: /New Task/ })).toBeNull();
  });

  it("selects the highlighted command with Enter", async () => {
    const user = userEvent.setup();
    const settings = vi.fn();
    render(<Harness items={buildItems({ settings })} />);
    fireEvent.keyDown(window, { key: "k", ctrlKey: true });

    const input = screen.getByRole("combobox", { name: "Command search" });
    await user.type(input, "settings");
    await user.keyboard("{Enter}");

    expect(settings).toHaveBeenCalledTimes(1);
    expect(screen.queryByRole("combobox")).toBeNull();
  });

  it("moves the selection with the arrow keys", async () => {
    const user = userEvent.setup();
    const dashboard = vi.fn();
    const settings = vi.fn();
    render(<Harness items={buildItems({ dashboard, settings })} />);
    fireEvent.keyDown(window, { key: "k", ctrlKey: true });

    await user.keyboard("{ArrowDown}{Enter}");

    expect(settings).toHaveBeenCalledTimes(1);
    expect(dashboard).not.toHaveBeenCalled();
  });

  it("pages with PageDown and PageUp", async () => {
    const user = userEvent.setup();
    const dashboard = vi.fn();
    const newTask = vi.fn();
    render(<Harness items={buildItems({ dashboard, newTask })} />);

    fireEvent.keyDown(window, { key: "k", ctrlKey: true });
    await user.keyboard("{PageDown}{Enter}");
    expect(newTask).toHaveBeenCalledTimes(1);

    fireEvent.keyDown(window, { key: "k", ctrlKey: true });
    await user.keyboard("{PageUp}{Enter}");
    expect(dashboard).toHaveBeenCalledTimes(1);
  });

  it("closes on Escape and restores focus to the opener", async () => {
    const user = userEvent.setup();
    render(<Harness items={buildItems()} />);

    const opener = screen.getByRole("button", { name: "Opener" });
    await user.click(opener);
    expect(document.activeElement).toBe(opener);

    fireEvent.keyDown(window, { key: "k", ctrlKey: true });
    const input = screen.getByRole("combobox", { name: "Command search" });
    expect(document.activeElement).toBe(input);

    await user.keyboard("{Escape}");

    expect(screen.queryByRole("combobox")).toBeNull();
    expect(document.activeElement).toBe(opener);
  });

  it("shows an empty state when nothing matches", async () => {
    const user = userEvent.setup();
    render(<Harness items={buildItems()} />);
    fireEvent.keyDown(window, { key: "k", ctrlKey: true });

    await user.type(screen.getByRole("combobox", { name: "Command search" }), "zzzz");

    expect(screen.getByRole("status").textContent).toContain("No matching commands");
  });

  it("announces the number of matching commands", async () => {
    const user = userEvent.setup();
    render(<Harness items={buildItems()} />);
    fireEvent.keyDown(window, { key: "k", ctrlKey: true });
    const input = screen.getByRole("combobox", { name: "Command search" });

    await user.type(input, "sett");
    expect(screen.getByRole("status").textContent).toBe("1 command");

    await user.clear(input);
    await user.type(input, "zzzz");
    expect(screen.getByRole("status").textContent).toBe("No matching commands");
  });

  it("keeps the empty message outside the listbox", async () => {
    const user = userEvent.setup();
    render(<Harness items={buildItems()} />);
    fireEvent.keyDown(window, { key: "k", ctrlKey: true });
    const input = screen.getByRole("combobox", { name: "Command search" });
    expect(input.getAttribute("aria-haspopup")).toBe("listbox");

    await user.type(input, "zzzz");

    const listbox = screen.getByRole("listbox", { name: "Commands" });
    const message = screen.getByText("No matching commands.");
    // A listbox may only contain options/groups, so the message lives beside it.
    expect(listbox.children.length).toBe(0);
    expect(listbox.contains(message)).toBe(false);
  });

  it("prefetches a result row once on hover and cancels on leave", () => {
    vi.useFakeTimers();
    try {
      const prefetch = vi.fn();
      render(
        <Harness
          items={[{ id: "dashboard", label: "Dashboard", group: "Go to", prefetch, run: () => {} }]}
        />,
      );
      fireEvent.keyDown(window, { key: "k", ctrlKey: true });
      const row = screen.getByText("Dashboard").closest('[role="option"]') as HTMLElement;

      fireEvent.mouseOver(row);
      act(() => vi.advanceTimersByTime(200));
      expect(prefetch).toHaveBeenCalledTimes(1);

      fireEvent.mouseOver(row);
      fireEvent.mouseOut(row, { relatedTarget: document.body });
      act(() => vi.advanceTimersByTime(200));
      expect(prefetch).toHaveBeenCalledTimes(1);
    } finally {
      vi.useRealTimers();
    }
  });
});
