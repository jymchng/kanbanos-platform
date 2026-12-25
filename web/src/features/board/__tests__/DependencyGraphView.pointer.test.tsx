import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { createEvent, fireEvent, render, screen } from "@testing-library/react";
import { MemoryRouter } from "react-router-dom";
import { beforeEach, describe, expect, it, vi } from "vitest";
import type { Card } from "@/lib/api";
import { DependencyGraphView } from "../DependencyGraphView";

const cards = [1, 2, 3, 4, 5].map((n) => ({
  id: `t${n}`, number: n, title: `Card ${n}`, type_key: "task", state_key: "ready", version: 1,
})) as Card[];
const dependencies = [1, 2, 3, 4].map((n) => ({ from_task_id: `t${n}`, to_task_id: `t${n + 1}`, type_key: "blocks" }));

const onOpenCard = vi.fn();
const canvas = () => screen.getByRole("group", { name: "Dependency graph canvas" });
const minimap = () => screen.getByRole("img", { name: "Dependency graph minimap" });
const node = (n: number) => document.querySelector(`[data-node-id="t${n}"]`)!;
const edge = (from: number) => screen.getByRole("button", { name: `#${from} blocks #${from + 1}` });
const edgeWidth = (from: number) => edge(from).querySelector("path:last-child")!.getAttribute("stroke-width");
function view() {
  const [x, y] = node(1).parentElement!.getAttribute("transform")!.match(/-?[\d.]+/g)!.map(Number);
  return { x, y };
}

// jsdom has neither PointerEvent coordinates nor pointer capture. This sends
// events as a browser does: to the capturing element once there is one, and
// the click after a release too.
let captured: Element | null = null;
function send(type: "pointerDown" | "pointerMove" | "pointerUp", target: Element, x: number, y: number, buttons: number) {
  const to = captured ?? target;
  const event = createEvent[type](to, { button: 0 });
  for (const [key, value] of Object.entries({ pointerId: 1, clientX: x, clientY: y, buttons })) {
    Object.defineProperty(event, key, { value });
  }
  fireEvent(to, event);
}
function press(target: Element, ...moves: [number, number][]) {
  send("pointerDown", target, 100, 100, 1);
  for (const [x, y] of moves) send("pointerMove", target, x, y, 1);
  const [x, y] = moves[moves.length - 1] ?? [100, 100];
  send("pointerUp", target, x, y, 0);
}
function click(target: Element, ...moves: [number, number][]) {
  press(target, ...moves);
  fireEvent.click(captured ?? target, { detail: 1 });
  captured = null;
}

describe("dependency graph with a pointer", () => {
  beforeEach(() => {
    onOpenCard.mockReset();
    captured = null;
    render(
      <QueryClientProvider client={new QueryClient()}>
        <MemoryRouter>
          <DependencyGraphView cards={cards} dependencies={dependencies} onOpenCard={onOpenCard} />
        </MemoryRouter>
      </QueryClientProvider>,
    );
    for (const element of [canvas(), minimap()]) element.setPointerCapture = () => void (captured = element);
  });

  it("opens a card on click, also when the pointer trembles", () => {
    click(node(2));
    expect(onOpenCard).toHaveBeenCalledWith("t2");
    click(node(3), [102, 101]);
    expect(onOpenCard).toHaveBeenLastCalledWith("t3");
    expect(view()).toEqual({ x: 32, y: 32 });
  });

  it("selects a link on click", () => {
    expect(edgeWidth(1)).toBe("1.5");
    click(edge(1));
    expect(edgeWidth(1)).toBe("4");
  });

  it("pans on a drag that starts on a card, without opening it", () => {
    click(node(2), [130, 100], [160, 90]);
    expect(view()).toEqual({ x: 92, y: 22 });
    expect(onOpenCard).not.toHaveBeenCalled();
    click(node(2));
    expect(onOpenCard).toHaveBeenCalledTimes(1);
  });

  it("does not open the card when the browser sends the click after a drag to the card", () => {
    press(node(2), [160, 90]);
    fireEvent.click(node(2), { detail: 1 });
    expect(onOpenCard).not.toHaveBeenCalled();
    fireEvent.click(node(2), { detail: 1 });
    expect(onOpenCard).toHaveBeenCalledTimes(1);
  });

  it("pans on a drag that starts on the empty canvas", () => {
    click(canvas(), [70, 100]);
    expect(view()).toEqual({ x: 2, y: 32 });
  });

  it("stops when the button was released outside the canvas", () => {
    send("pointerDown", node(2), 100, 100, 1);
    send("pointerMove", canvas(), 200, 100, 0);
    expect(view()).toEqual({ x: 32, y: 32 });
  });

  it("does not move a card that a tap focuses, which happens after the release", () => {
    press(node(5));
    fireEvent.mouseDown(node(5));
    fireEvent.focus(node(5));
    expect(view()).toEqual({ x: 32, y: 32 });
  });

  it("moves the view from the minimap by press and drag, without opening a card", () => {
    click(minimap());
    const pressed = view();
    expect(pressed).not.toEqual({ x: 32, y: 32 });
    click(minimap(), [10, 100]);
    expect(view()).not.toEqual(pressed);
    expect(onOpenCard).not.toHaveBeenCalled();
  });
});
