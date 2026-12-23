import { useState } from "react";
import { fireEvent, render, screen } from "@testing-library/react";
import { describe, expect, it } from "vitest";
import { Tabs } from "../Tabs";

const items = [
  { key: "details", label: "Details" },
  { key: "thread", label: "Thread" },
  { key: "activity", label: "Activity" },
];

function Harness() {
  const [value, setValue] = useState("details");
  return <Tabs items={items} value={value} onChange={setValue} />;
}

describe("Tabs keyboard navigation", () => {
  it("uses a roving tabindex", () => {
    render(<Harness />);
    expect(screen.getByRole("tab", { name: "Details" }).tabIndex).toBe(0);
    expect(screen.getByRole("tab", { name: "Thread" }).tabIndex).toBe(-1);
  });

  it("moves and activates with arrow keys, wrapping at both ends", () => {
    render(<Harness />);
    const tablist = screen.getByRole("tablist");

    fireEvent.keyDown(tablist, { key: "ArrowRight" });
    expect(screen.getByRole("tab", { name: "Thread" }).getAttribute("aria-selected")).toBe("true");
    expect(document.activeElement).toBe(screen.getByRole("tab", { name: "Thread" }));

    fireEvent.keyDown(tablist, { key: "ArrowLeft" });
    expect(document.activeElement).toBe(screen.getByRole("tab", { name: "Details" }));

    fireEvent.keyDown(tablist, { key: "ArrowLeft" });
    expect(screen.getByRole("tab", { name: "Activity" }).getAttribute("aria-selected")).toBe("true");
  });

  it("supports Home and End", () => {
    render(<Harness />);
    const tablist = screen.getByRole("tablist");

    fireEvent.keyDown(tablist, { key: "End" });
    expect(document.activeElement).toBe(screen.getByRole("tab", { name: "Activity" }));
    fireEvent.keyDown(tablist, { key: "Home" });
    expect(document.activeElement).toBe(screen.getByRole("tab", { name: "Details" }));
  });
});
