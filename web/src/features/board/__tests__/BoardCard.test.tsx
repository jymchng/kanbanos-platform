import { useState } from "react";
import { fireEvent, render, screen } from "@testing-library/react";
import { beforeEach, describe, expect, it, vi } from "vitest";
import type { Card } from "@/lib/api";
import { cardRenderCount, resetCardRenderCounts } from "@/lib/renderStats";
import { BoardCard } from "../BoardCard";

const noop = () => {};
const nameById = new Map([
  ["agent-1", "Ada Agent"],
  ["agent-2", "Grace Hopper"],
]);

function makeCard(id: string, overrides: Partial<Card> = {}): Card {
  return {
    id,
    number: id === "a" ? 1 : 2,
    title: `Task ${id}`,
    type_key: "task",
    state_key: "ready",
    version: 1,
    assignee_ids: ["agent-1"],
    ...overrides,
  };
}

interface HarnessProps {
  initial: Card[];
}

function Harness({ initial }: HarnessProps) {
  const [cards, setCards] = useState(initial);
  return (
    <div>
      <button
        type="button"
        onClick={() =>
          setCards((current) => current.map((card) => (card.id === "a" ? { ...card, title: "Renamed" } : card)))
        }
      >
        rename a
      </button>
      {cards.map((card) => (
        <BoardCard
          key={card.id}
          card={card}
          nameById={nameById}
          dragging={false}
          onOpen={noop}
          onDragStart={noop}
          onDragEnd={noop}
          onKeyboardMove={noop}
          onCancel={noop}
        />
      ))}
    </div>
  );
}

describe("BoardCard", () => {
  beforeEach(() => resetCardRenderCounts());

  it("does not re-render when an unrelated card changes", () => {
    render(<Harness initial={[makeCard("a"), makeCard("b")]} />);
    resetCardRenderCounts();

    fireEvent.click(screen.getByRole("button", { name: "rename a" }));

    expect(cardRenderCount("a")).toBe(1);
    expect(cardRenderCount("b")).toBe(0);
  });

  it("renders assignee initials from the stable name map", () => {
    render(<Harness initial={[makeCard("a", { assignee_ids: ["agent-1", "agent-2"] })]} />);
    expect(screen.getByTitle("Ada Agent")).toBeTruthy();
    expect(screen.getByTitle("Grace Hopper")).toBeTruthy();
  });

  it("marks a blocked card", () => {
    render(
      <BoardCard
        card={makeCard("a", { blocked: true })}
        nameById={nameById}
        dragging={false}
        onOpen={noop}
        onDragStart={noop}
        onDragEnd={noop}
        onKeyboardMove={noop}
        onCancel={noop}
      />,
    );
    expect(screen.getByText("blocked")).toBeTruthy();
  });

  it("keeps keyboard moves working", () => {
    const onOpen = vi.fn();
    const onKeyboardMove = vi.fn();
    render(
      <BoardCard
        card={makeCard("a")}
        nameById={nameById}
        dragging={false}
        onOpen={onOpen}
        onDragStart={noop}
        onDragEnd={noop}
        onKeyboardMove={onKeyboardMove}
        onCancel={noop}
      />,
    );
    const card = screen.getByRole("button", { name: /Task #1/ });

    fireEvent.keyDown(card, { key: "Enter" });
    fireEvent.keyDown(card, { key: "m" });
    fireEvent.keyDown(card, { key: "ArrowRight" });
    fireEvent.keyDown(card, { key: "ArrowLeft" });

    expect(onOpen).toHaveBeenCalledWith("a");
    expect(onKeyboardMove.mock.calls.map((call) => call[1])).toEqual(["menu", "next", "previous"]);
  });
});
