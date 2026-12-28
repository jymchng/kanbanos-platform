import { useState } from "react";
import { act, fireEvent, render, screen, within } from "@testing-library/react";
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
          onQuickEdit={noop}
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

  it("shows an assignee once, not again as an agent", () => {
    render(<Harness initial={[makeCard("a", { assignee_ids: ["agent-1"], agent_id: "agent-1" })]} />);
    expect(screen.queryByTitle(/^Agent: /)).toBeNull();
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
        onQuickEdit={noop}
      />,
    );
    expect(screen.getByText("blocked")).toBeTruthy();
  });

  it("passes the card id to intent prefetch", () => {
    const prefetch = vi.fn();
    render(
      <BoardCard
        card={makeCard("a")}
        nameById={nameById}
        dragging={false}
        onOpen={noop}
        onDragStart={noop}
        onDragEnd={noop}
        onKeyboardMove={noop}
        onCancel={noop}
        onQuickEdit={noop}
        onIntentPrefetch={prefetch}
      />,
    );
    vi.useFakeTimers();
    try {
      fireEvent.mouseEnter(screen.getByRole("group", { name: /Task #1/ }));
      vi.advanceTimersByTime(200);
      expect(prefetch).toHaveBeenCalledWith("a");
    } finally {
      vi.useRealTimers();
    }
  });

  it("keeps keyboard moves working and opens quick edit on Enter", () => {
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
        onQuickEdit={noop}
      />,
    );
    const card = screen.getByRole("group", { name: /Task #1/ });

    fireEvent.keyDown(card, { key: "o" });
    fireEvent.keyDown(card, { key: "m" });
    fireEvent.keyDown(card, { key: "ArrowRight" });
    fireEvent.keyDown(card, { key: "ArrowLeft" });
    fireEvent.keyDown(card, { key: "Enter" });

    expect(onOpen).toHaveBeenCalledWith("a");
    expect(onKeyboardMove.mock.calls.map((call) => call[1])).toEqual(["menu", "next", "previous"]);
    expect(screen.getByLabelText("Card title")).toBeTruthy();
  });

  it("saves title, priority and due date from the inline editor", () => {
    const onQuickEdit = vi.fn();
    const card = makeCard("a", {
      title: "Old title",
      priority: "high",
      due_date: "2026-12-01T12:00:00Z",
    });
    render(
      <BoardCard
        card={card}
        nameById={nameById}
        dragging={false}
        onOpen={noop}
        onDragStart={noop}
        onDragEnd={noop}
        onKeyboardMove={noop}
        onCancel={noop}
        onQuickEdit={onQuickEdit}
      />,
    );

    fireEvent.doubleClick(screen.getByText("Old title"));
    fireEvent.change(screen.getByLabelText("Card title"), { target: { value: "New title" } });
    fireEvent.change(screen.getByLabelText("Card priority"), { target: { value: "medium" } });
    fireEvent.change(screen.getByLabelText("Card due date"), { target: { value: "2026-12-31" } });
    fireEvent.submit(screen.getByLabelText("Card title").closest("form")!);

    expect(onQuickEdit).toHaveBeenCalledWith(card, {
      title: "New title",
      priority: "medium",
      due_date: new Date(2026, 11, 31).toISOString(),
    });
    expect(document.activeElement).toBe(screen.getByRole("group", { name: /Task #1/ }));
  });

  it("cancels on Escape without saving", () => {
    const onQuickEdit = vi.fn();
    render(
      <BoardCard
        card={makeCard("a", { title: "Keep me" })}
        nameById={nameById}
        dragging={false}
        onOpen={noop}
        onDragStart={noop}
        onDragEnd={noop}
        onKeyboardMove={noop}
        onCancel={noop}
        onQuickEdit={onQuickEdit}
      />,
    );

    fireEvent.doubleClick(screen.getByText("Keep me"));
    fireEvent.change(screen.getByLabelText("Card title"), { target: { value: "Discard me" } });
    fireEvent.keyDown(screen.getByLabelText("Card title"), { key: "Escape" });

    expect(onQuickEdit).not.toHaveBeenCalled();
    expect(screen.queryByLabelText("Card title")).toBeNull();
    expect(screen.getByText("Keep me")).toBeTruthy();
    // Escape returns keyboard focus to the card instead of dropping it on body.
    expect(document.activeElement).toBe(screen.getByRole("group", { name: /Task #1/ }));
  });

  it("saves when focus leaves the editor", () => {
    const onQuickEdit = vi.fn();
    render(
      <BoardCard
        card={makeCard("a", { title: "Blur me" })}
        nameById={nameById}
        dragging={false}
        onOpen={noop}
        onDragStart={noop}
        onDragEnd={noop}
        onKeyboardMove={noop}
        onCancel={noop}
        onQuickEdit={onQuickEdit}
      />,
    );

    fireEvent.doubleClick(screen.getByText("Blur me"));
    const input = screen.getByLabelText("Card title");
    fireEvent.change(input, { target: { value: "Saved on blur" } });
    fireEvent.blur(input, { relatedTarget: document.body });

    expect(onQuickEdit).toHaveBeenCalledWith(expect.objectContaining({ id: "a" }), {
      title: "Saved on blur",
    });
  });

  it("labels an overdue due date with text, not only colour", () => {
    render(<Harness initial={[makeCard("a", { due_date: "2020-01-01T00:00:00Z" })]} />);
    expect(screen.getByText("overdue")).toBeTruthy();
  });

  it("isolates mixed-direction titles with dir=auto", () => {
    const mixed = "مرحبا ABC-123 שלום";
    render(<Harness initial={[makeCard("a", { title: mixed })]} />);
    expect(screen.getByText(mixed).getAttribute("dir")).toBe("auto");
  });

  it("conveys selection in its label instead of aria-pressed on a group", () => {
    render(
      <BoardCard
        card={makeCard("a")}
        nameById={nameById}
        dragging={false}
        selected
        onOpen={noop}
        onDragStart={noop}
        onDragEnd={noop}
        onKeyboardMove={noop}
        onCancel={noop}
        onQuickEdit={noop}
      />,
    );
    const card = screen.getByRole("group", { name: /Task #1/ });
    // aria-pressed is not allowed on role=group (axe aria-allowed-attr).
    expect(card.hasAttribute("aria-pressed")).toBe(false);
    expect(card.getAttribute("aria-label")).toMatch(/Selected\.$/);
  });

  it("gives the card menu a 24px target", () => {
    render(<Harness initial={[makeCard("a")]} />);
    const menu = screen.getByRole("button", { name: "Card menu for #1" });
    expect(menu.className).toContain("h-6");
    expect(menu.className).toContain("w-6");
  });

  it("opens the card menu with focus on its first action and closes on Escape", () => {
    render(<Harness initial={[makeCard("a")]} />);
    const trigger = screen.getByRole("button", { name: "Card menu for #1" });
    fireEvent.click(trigger);

    const menu = screen.getByRole("menu", { name: "Actions for card #1" });
    const item = within(menu).getByRole("menuitem", { name: "Open" });
    expect(document.activeElement).toBe(item);

    fireEvent.keyDown(item, { key: "Escape" });
    expect(screen.queryByRole("menu")).toBeNull();
    expect(document.activeElement).toBe(trigger);
  });

  it("opens, moves, assigns and cancels from the card menu, and returns focus to it", () => {
    const calls = { onOpen: vi.fn(), onKeyboardMove: vi.fn(), onAssign: vi.fn(), onCancel: vi.fn() };
    const card = makeCard("a");
    render(
      <BoardCard
        card={card}
        nameById={nameById}
        dragging={false}
        onDragStart={noop}
        onDragEnd={noop}
        onQuickEdit={noop}
        {...calls}
      />,
    );
    const trigger = screen.getByRole("button", { name: "Card menu for #1" });
    for (const name of ["Open", "Move…", "Assign…", "Cancel card"]) {
      fireEvent.click(trigger);
      fireEvent.click(screen.getByRole("menuitem", { name }));
      expect(screen.queryByRole("menu")).toBeNull();
      expect(document.activeElement).toBe(trigger);
    }
    expect(calls.onOpen.mock.calls).toEqual([[card.id]]);
    expect(calls.onKeyboardMove.mock.calls).toEqual([[card, "menu"]]);
    expect(calls.onAssign.mock.calls).toEqual([[card]]);
    expect(calls.onCancel.mock.calls).toEqual([[card]]);
  });

  it("prefetches once on hover and cancels when the pointer leaves", () => {
    vi.useFakeTimers();
    try {
      const onIntentPrefetch = vi.fn();
      render(
        <BoardCard
          card={makeCard("a")}
          nameById={nameById}
          dragging={false}
          onOpen={noop}
          onDragStart={noop}
          onDragEnd={noop}
          onKeyboardMove={noop}
          onCancel={noop}
          onQuickEdit={noop}
          onIntentPrefetch={onIntentPrefetch}
        />,
      );
      const card = screen.getByRole("group", { name: /Task #1/ });

      fireEvent.mouseEnter(card);
      act(() => vi.advanceTimersByTime(200));
      expect(onIntentPrefetch).toHaveBeenCalledTimes(1);

      fireEvent.mouseEnter(card);
      fireEvent.mouseLeave(card);
      act(() => vi.advanceTimersByTime(200));
      expect(onIntentPrefetch).toHaveBeenCalledTimes(1);
    } finally {
      vi.useRealTimers();
    }
  });
});

describe("BoardCard quick-edit shortcuts", () => {
  it.each([
    ["e", "Card title"],
    ["p", "Card priority"],
    ["d", "Card due date"],
  ])("opens the %s quick-edit field", (key, label) => {
    render(
      <BoardCard
        card={makeCard("a", { priority: "high", due_date: "2026-12-01T00:00:00Z" })}
        nameById={nameById}
        dragging={false}
        onOpen={noop}
        onDragStart={noop}
        onDragEnd={noop}
        onKeyboardMove={noop}
        onCancel={noop}
        onQuickEdit={noop}
      />,
    );
    fireEvent.keyDown(screen.getByRole("group", { name: /Task #1/ }), { key });
    expect(screen.getByLabelText(label)).toBeTruthy();
  });
});
