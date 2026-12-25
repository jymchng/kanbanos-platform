import { useState } from "react";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { fireEvent, render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { MemoryRouter } from "react-router-dom";
import { beforeEach, describe, expect, it } from "vitest";
import { Drawer } from "@/components/ui/Drawer";
import type { Card } from "@/lib/api";
import { shortcutGroups } from "@/features/shell/shortcuts";
import { DependencyGraphView } from "../DependencyGraphView";

const cards = [1, 2, 3, 4, 5].map((n) => ({
  id: `t${n}`, number: n, title: `Card ${n}`, type_key: "task", state_key: "ready", version: 1,
})) as Card[];
const dependencies = [1, 2, 3, 4].map((n) => ({ from_task_id: `t${n}`, to_task_id: `t${n + 1}`, type_key: "blocks" }));

function Graph() {
  const [openId, setOpenId] = useState<string | null>(null);
  return (
    <>
      <DependencyGraphView cards={cards} dependencies={dependencies} onOpenCard={setOpenId} />
      {openId ? (
        <Drawer open onClose={() => setOpenId(null)} title={`Task ${openId}`}>
          <button type="button">Inside</button>
        </Drawer>
      ) : null}
    </>
  );
}

const canvas = () => screen.getByRole("group", { name: "Dependency graph canvas" });
const node = (n: number) => document.querySelector<SVGGElement>(`[data-node-id="t${n}"]`)!;
function view() {
  const [x, y, scale] = node(1).parentElement!.getAttribute("transform")!.match(/-?[\d.]+/g)!.map(Number);
  return { x, y, scale };
}

describe("dependency graph from the keyboard", () => {
  beforeEach(() => {
    render(
      <QueryClientProvider client={new QueryClient()}>
        <MemoryRouter><Graph /></MemoryRouter>
      </QueryClientProvider>,
    );
  });

  it("pans, zooms and resets", async () => {
    canvas().focus();
    expect(document.activeElement).toBe(canvas());
    await userEvent.keyboard("{ArrowRight}{ArrowDown}");
    expect(view()).toEqual({ x: -28, y: -28, scale: 1 });
    await userEvent.keyboard("{ArrowLeft}{ArrowUp}");
    expect(view()).toEqual({ x: 32, y: 32, scale: 1 });
    await userEvent.keyboard("+");
    expect(view().scale).toBe(1.25);
    await userEvent.keyboard("--");
    expect(view().scale).toBeCloseTo(0.8);
    await userEvent.keyboard("0");
    expect(view()).toEqual({ x: 32, y: 32, scale: 1 });
  });

  it("pans while a card has focus and leaves browser shortcuts alone", async () => {
    node(1).focus();
    await userEvent.keyboard("{ArrowDown}");
    expect(view().y).toBe(-28);
    expect(fireEvent.keyDown(canvas(), { key: "+", ctrlKey: true })).toBe(true);
    expect(view().scale).toBe(1);
  });

  it("shows the keys next to the graph and in the shortcut sheet", () => {
    const hint = document.getElementById(canvas().getAttribute("aria-describedby")!)!;
    expect(hint.textContent).toMatch(/arrow keys pan.*\+ and − zoom.*0 resets/i);
    const keys = shortcutGroups().find((group) => group.context === "Dependency graph")?.shortcuts.flatMap((s) => s.keys);
    expect(keys).toEqual(expect.arrayContaining(["←", "→", "↑", "↓", "+", "−", "0"]));
  });

  it("draws a focus ring on cards, also on dimmed ones", () => {
    expect(node(1).querySelector("[data-focus-ring]")!.getAttribute("class")).toContain("group-focus-visible:opacity-100");
    expect(node(1).getAttribute("class")).toContain("focus-visible:opacity-100");
  });

  it("brings a card that receives focus into view, but not under the pointer", () => {
    fireEvent.focus(node(1));
    expect(view()).toEqual({ x: 32, y: 32, scale: 1 });
    canvas().setPointerCapture = () => {};
    fireEvent.pointerDown(node(5), { button: 0 });
    fireEvent.focus(node(5));
    expect(view().x).toBe(32);
    fireEvent.pointerCancel(node(5));
    fireEvent.focus(node(5));
    expect(view().x).toBeLessThan(0);
  });

  it("returns focus to the card when the drawer closes", async () => {
    node(2).focus();
    await userEvent.keyboard("{Enter}");
    expect(screen.getByRole("dialog", { name: "Task t2" })).toBeTruthy();
    await userEvent.click(screen.getByRole("button", { name: "Close panel" }));
    expect(document.activeElement).toBe(node(2));
  });

  it("does not make the minimap a tab stop", () => {
    const minimap = screen.getByRole("img", { name: "Dependency graph minimap" });
    expect(minimap.hasAttribute("tabindex")).toBe(false);
    expect(minimap.querySelector("[tabindex]")).toBeNull();
  });
});
