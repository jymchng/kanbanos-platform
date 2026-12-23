import { render, screen } from "@testing-library/react";
import { describe, expect, it, vi } from "vitest";
import { Drawer } from "../Drawer";

describe("Drawer", () => {
  it("uses dialog semantics on a div, not a complementary aside", () => {
    render(
      <Drawer open onClose={vi.fn()} title="Details">
        <button type="button">Action</button>
      </Drawer>,
    );
    const dialog = screen.getByRole("dialog", { name: "Details" });
    // role=dialog is not allowed on <aside> (axe aria-allowed-role).
    expect(dialog.tagName).toBe("DIV");
    expect(dialog.getAttribute("aria-modal")).toBe("true");
  });
});
