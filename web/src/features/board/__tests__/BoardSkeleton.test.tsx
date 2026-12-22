import { render, screen } from "@testing-library/react";
import { describe, expect, it, vi } from "vitest";
import type { Card, ColumnWithCards } from "@/lib/api";
import { BoardCard } from "../BoardCard";
import { BOARD_COLUMN_WIDTH_CLASS, BoardColumn } from "../BoardColumn";
import { BOARD_CARD_SKELETON_HEIGHT, BoardCardSkeleton, BoardColumnSkeleton, BoardSkeleton } from "../BoardSkeleton";

const noop = () => {};

const card: Card = {
  id: "card-1",
  number: 7,
  title: "A real card",
  type_key: "task",
  state_key: "ready",
  version: 1,
  assignee_ids: ["agent-1"],
  tags: ["go"],
};

const column: ColumnWithCards = {
  column: { key: "ready", label: "Ready", state_keys: ["ready"], color: "#22c55e" },
  cards: [],
  wip_usage: 0,
  wip_limit: null,
  over_limit: false,
};

describe("BoardSkeleton", () => {
  it("renders a placeholder column per column and a card per requested slot", () => {
    render(<BoardSkeleton columns={3} cardsPerColumn={2} />);
    expect(screen.getAllByTestId("board-column-skeleton")).toHaveLength(3);
    expect(screen.getAllByTestId("board-card-skeleton")).toHaveLength(6);
    expect(screen.getByRole("status").getAttribute("aria-busy")).toBe("true");
  });

  it("uses the real column width so the board does not reflow when data arrives", () => {
    const { container: skeleton } = render(<BoardColumnSkeleton cards={0} />);
    const { container: real } = render(
      <BoardColumn
        column={column}
        dragOver={false}
        onDragOver={noop}
        onDragLeave={noop}
        onDrop={noop}
      >
        <span />
      </BoardColumn>,
    );
    const skeletonColumn = skeleton.firstElementChild as HTMLElement;
    const realColumn = real.firstElementChild as HTMLElement;
    for (const token of BOARD_COLUMN_WIDTH_CLASS.split(" ")) {
      expect(realColumn.className.split(" ")).toContain(token);
      expect(skeletonColumn.className.split(" ")).toContain(token);
    }
  });

  it("reserves the virtualized card height to avoid layout shift", () => {
    render(<BoardCardSkeleton />);
    const skeleton = screen.getByTestId("board-card-skeleton");
    expect((skeleton as HTMLElement).style.height).toBe(`${BOARD_CARD_SKELETON_HEIGHT}px`);
    expect(BOARD_CARD_SKELETON_HEIGHT).toBe(104);
  });

  it("matches the real card's padding and border box", () => {
    const { container: skeleton } = render(<BoardCardSkeleton />);
    const { container: real } = render(
      <BoardCard
        card={card}
        nameById={new Map([["agent-1", "Ada Agent"]])}
        dragging={false}
        onOpen={noop}
        onDragStart={noop}
        onDragEnd={noop}
        onKeyboardMove={noop}
        onCancel={noop} onQuickEdit={noop}
      />,
    );
    const classes = (el: Element) => el.className.split(" ");
    const skeletonClasses = classes(skeleton.firstElementChild as Element);
    const realClasses = classes(real.firstElementChild as Element);
    for (const token of ["rounded", "border", "p-3"]) {
      expect(realClasses).toContain(token);
      expect(skeletonClasses).toContain(token);
    }
  });

  it("matches the rendered board skeleton snapshot", () => {
    const { container } = render(<BoardSkeleton columns={2} cardsPerColumn={2} />);
    expect(container).toMatchSnapshot();
  });
});

// Keep the unused import guard happy in strict TS configs.
void vi;
