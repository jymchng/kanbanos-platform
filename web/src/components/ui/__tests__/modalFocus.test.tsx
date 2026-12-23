import { useState } from "react";
import { render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { describe, expect, it } from "vitest";
import { Dialog } from "../Dialog";
import { Drawer } from "../Drawer";

function DialogHarness() {
  const [open, setOpen] = useState(false);
  return (
    <div>
      <button type="button" onClick={() => setOpen(true)}>
        Open dialog
      </button>
      <Dialog open={open} onClose={() => setOpen(false)} title="Test dialog">
        <button type="button">First action</button>
        <button type="button">Last action</button>
      </Dialog>
    </div>
  );
}

function StackedHarness() {
  const [drawer, setDrawer] = useState(false);
  const [dialog, setDialog] = useState(false);
  return (
    <div>
      <button type="button" onClick={() => setDrawer(true)}>
        Open drawer
      </button>
      <Drawer open={drawer} onClose={() => setDrawer(false)} title="Test drawer">
        <button type="button">Drawer action</button>
        <button type="button" onClick={() => setDialog(true)}>
          Open nested dialog
        </button>
      </Drawer>
      <Dialog open={dialog} onClose={() => setDialog(false)} title="Nested dialog">
        <button type="button">Dialog first</button>
        <button type="button">Dialog last</button>
      </Dialog>
    </div>
  );
}

function DrawerHarness() {
  const [open, setOpen] = useState(false);
  return (
    <div>
      <button type="button" onClick={() => setOpen(true)}>
        Open drawer
      </button>
      <Drawer open={open} onClose={() => setOpen(false)} title="Test drawer">
        <button type="button">Drawer action</button>
      </Drawer>
    </div>
  );
}

describe("modal focus management", () => {
  it("moves focus into the dialog and wraps Tab at both ends", async () => {
    const user = userEvent.setup();
    render(<DialogHarness />);
    await user.click(screen.getByRole("button", { name: "Open dialog" }));

    const close = screen.getByRole("button", { name: "Close dialog" });
    const first = screen.getByRole("button", { name: "First action" });
    const last = screen.getByRole("button", { name: "Last action" });
    expect(document.activeElement).toBe(first);

    last.focus();
    await user.tab();
    expect(document.activeElement).toBe(close);

    await user.tab({ shift: true });
    expect(document.activeElement).toBe(last);
  });

  it("closes on Escape and restores focus to the opener", async () => {
    const user = userEvent.setup();
    render(<DialogHarness />);
    const opener = screen.getByRole("button", { name: "Open dialog" });
    await user.click(opener);
    expect(screen.getByRole("dialog")).toBeTruthy();

    await user.keyboard("{Escape}");
    expect(screen.queryByRole("dialog")).toBeNull();
    expect(document.activeElement).toBe(opener);
  });

  it("traps Tab inside the drawer and restores focus on close", async () => {
    const user = userEvent.setup();
    render(<DrawerHarness />);
    const opener = screen.getByRole("button", { name: "Open drawer" });
    await user.click(opener);

    const close = screen.getByRole("button", { name: "Close panel" });
    const action = screen.getByRole("button", { name: "Drawer action" });
    expect(document.activeElement).toBe(action);

    await user.tab();
    expect(document.activeElement).toBe(close);
    await user.tab({ shift: true });
    expect(document.activeElement).toBe(action);

    await user.keyboard("{Escape}");
    expect(screen.queryByRole("dialog")).toBeNull();
    expect(document.activeElement).toBe(opener);
  });

  it("keeps Tab inside a dialog opened over a drawer", async () => {
    const user = userEvent.setup();
    render(<StackedHarness />);
    await user.click(screen.getByRole("button", { name: "Open drawer" }));
    await user.click(screen.getByRole("button", { name: "Open nested dialog" }));

    const dialog = screen.getByRole("dialog", { name: "Nested dialog" });
    const last = screen.getByRole("button", { name: "Dialog last" });
    last.focus();
    await user.tab();
    expect(dialog.contains(document.activeElement)).toBe(true);

    await user.tab({ shift: true });
    expect(dialog.contains(document.activeElement)).toBe(true);
  });
});
