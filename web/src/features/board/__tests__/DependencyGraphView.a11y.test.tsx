import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { fireEvent, render, screen, within } from "@testing-library/react";
import { MemoryRouter } from "react-router-dom";
import { beforeEach, describe, expect, it } from "vitest";
import type { Card } from "@/lib/api";
import { DependencyGraphView } from "../DependencyGraphView";

const cards = [1, 2, 3, 4, 5].map((n) => ({
  id: `t${n}`, number: n, title: `Card ${n}`, type_key: "task", state_key: "ready", version: 1,
})) as Card[];
const dependencies = [1, 2, 3, 4].map((n) => ({ from_task_id: `t${n}`, to_task_id: `t${n + 1}`, type_key: "blocks" }));

const graph = () => screen.getByRole("group", { name: "Task dependency graph, 5 cards, 4 links" });
const edge = (from: number) => screen.getByRole("button", { name: `#${from} blocks #${from + 1}` });
function view() {
  const layer = document.querySelector("[data-node-id]")!.parentElement!;
  const [x, y] = layer.getAttribute("transform")!.match(/-?[\d.]+/g)!.map(Number);
  return { x, y };
}

describe("dependency graph for assistive technology", () => {
  beforeEach(() => {
    render(
      <QueryClientProvider client={new QueryClient()}>
        <MemoryRouter><DependencyGraphView cards={cards} dependencies={dependencies} /></MemoryRouter>
      </QueryClientProvider>,
    );
  });

  it("holds the cards and links in a named group with a summary, not in an image", () => {
    const buttons = within(graph()).getAllByRole("button").map((button) => button.getAttribute("aria-label"));
    expect(buttons).toEqual([
      "#1 blocks #2", "#2 blocks #3", "#3 blocks #4", "#4 blocks #5",
      "#1 Card 1, ready", "#2 Card 2, ready", "#3 Card 3, ready", "#4 Card 4, ready", "#5 Card 5, ready",
    ]);
    expect(edge(1).closest("[role=img]")).toBeNull();
  });

  it("brings a link that receives focus into view", () => {
    fireEvent.focus(edge(1));
    expect(view()).toEqual({ x: 32, y: 32 });
    fireEvent.focus(edge(4));
    expect(view().x).toBeLessThan(0);
  });

  it("does not move the graph when a link is pressed", () => {
    screen.getByRole("group", { name: "Dependency graph canvas" }).setPointerCapture = () => {};
    fireEvent.pointerDown(edge(4), { button: 0 });
    fireEvent.focus(edge(4));
    expect(view()).toEqual({ x: 32, y: 32 });
  });

  it("marks the focused link with a ring, also when it is dimmed", () => {
    expect(edge(1).querySelector("[data-focus-ring]")!.getAttribute("class")).toContain("group-focus-visible:opacity-100");
    expect(edge(1).getAttribute("class")).toContain("focus-visible:opacity-100");
  });
});
