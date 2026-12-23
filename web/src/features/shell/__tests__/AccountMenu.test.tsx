import { fireEvent, render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { describe, expect, it, vi } from "vitest";
import type { SessionIdentity } from "@/lib/api";
import { AccountMenu } from "../AccountMenu";

const identity: SessionIdentity = {
  id: "u1",
  type: "human",
  username: "alice",
  display_name: "Alice Admin",
  tenant_id: "t1",
  tenant_slug: "acme",
};

describe("AccountMenu", () => {
  it("focuses the first action on open and closes on Escape with focus back on the trigger", async () => {
    const user = userEvent.setup();
    render(<AccountMenu identity={identity} onLogout={vi.fn()} />);

    const trigger = screen.getByRole("button", { name: "Account menu" });
    await user.click(trigger);

    const signOut = screen.getByRole("menuitem", { name: "Sign out" });
    expect(document.activeElement).toBe(signOut);

    fireEvent.keyDown(window, { key: "Escape" });
    expect(screen.queryByRole("menu", { name: "Account" })).toBeNull();
    expect(document.activeElement).toBe(trigger);
  });

  it("signs out through the menu action", async () => {
    const user = userEvent.setup();
    const onLogout = vi.fn();
    render(<AccountMenu identity={identity} onLogout={onLogout} />);

    await user.click(screen.getByRole("button", { name: "Account menu" }));
    await user.click(screen.getByRole("menuitem", { name: "Sign out" }));

    expect(onLogout).toHaveBeenCalledTimes(1);
  });

  it("exposes menu semantics and moves between items with the arrow keys", async () => {
    const user = userEvent.setup();
    render(<AccountMenu identity={identity} onLogout={vi.fn()} />);
    await user.click(screen.getByRole("button", { name: "Account menu" }));

    expect(screen.getByRole("menu", { name: "Account" })).toBeTruthy();
    const item = screen.getByRole("menuitem", { name: "Sign out" });
    expect(document.activeElement).toBe(item);
    fireEvent.keyDown(item, { key: "ArrowDown" });
    expect(document.activeElement).toBe(item);
  });

  it("closes on an outside click and removes the Escape listener", async () => {
    const user = userEvent.setup();
    render(<AccountMenu identity={identity} onLogout={vi.fn()} />);
    const trigger = screen.getByRole("button", { name: "Account menu" });
    await user.click(trigger);

    await user.click(screen.getByRole("button", { name: "Close account menu" }));
    expect(screen.queryByRole("menu", { name: "Account" })).toBeNull();

    // The window listener is gone: Escape must not pull focus back to the trigger.
    fireEvent.keyDown(window, { key: "Escape" });
    expect(document.activeElement).not.toBe(trigger);
  });
});
