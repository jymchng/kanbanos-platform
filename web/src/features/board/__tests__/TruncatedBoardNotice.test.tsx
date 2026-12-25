import { render, screen } from "@testing-library/react";
import { describe, expect, it } from "vitest";
import type { BoardSnapshot } from "@/lib/api";
import { BoardColumn } from "../BoardColumn";
import { TruncatedBoardNotice } from "../TruncatedBoardNotice";
import { moveCardInSnapshot } from "../useMoveCard";

describe("truncated board", () => {
  it("says how many cards are shown and how many exist", () => {
    render(<TruncatedBoardNotice snapshot={{ truncated: true, limit: 1000, total: 1240 }} />);
    expect(screen.getByRole("status").textContent).toContain("Showing the newest 1,000 of 1,240 cards.");
  });

  it("stays silent when every card is shown", () => {
    const { container } = render(<TruncatedBoardNotice snapshot={{ truncated: false, limit: 1000, total: 240 }} />);
    expect(container.innerHTML).toBe("");
  });

  it("shows the full column count next to the loaded cards", () => {
    render(
      <BoardColumn
        column={{
          column: { key: "review", label: "Review", state_keys: ["review"], position: 0 },
          cards: [],
          card_count: 30,
          wip_usage: 25,
          wip_limit: 10,
          over_limit: true,
        }}
        dragOver={false}
        onDragOver={() => {}}
        onDragLeave={() => {}}
        onDrop={() => {}}
        truncated
      >
        {null}
      </BoardColumn>,
    );
    expect(screen.getByText("0/30")).toBeTruthy();
  });

  it("keeps the counts of cards it does not hold when a card moves", () => {
    const column = (key: string, count: number, limit: number | null) => ({
      column: { key, label: key, state_keys: [key], position: 0 },
      cards: [] as BoardSnapshot["columns"][number]["cards"],
      card_count: count,
      wip_usage: count,
      wip_limit: limit,
      over_limit: false,
    });
    const ready = column("ready", 40, null);
    ready.cards = [{ id: "c1", number: 1, title: "One", type_key: "task", state_key: "ready", version: 1 }] as typeof ready.cards;
    const snapshot = { columns: [ready, column("review", 25, 25)], total: 65, truncated: true, limit: 1 } as BoardSnapshot;
    const [source, target] = moveCardInSnapshot(snapshot, "c1", "review").columns;
    expect([source.wip_usage, source.card_count]).toEqual([39, 39]);
    expect([target.wip_usage, target.card_count, target.over_limit]).toEqual([26, 26, true]);
  });
});
