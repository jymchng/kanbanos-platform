import { useState } from "react";
import { fireEvent, render, screen } from "@testing-library/react";
import { describe, expect, it, vi } from "vitest";
import type { Card, ColumnWithCards } from "@/lib/api";
import { BoardCard } from "../BoardCard";
import { BoardColumn } from "../BoardColumn";

const noop = () => {};
const nameById = new Map<string, string>();

const card: Card = {
  id: "task-a",
  number: 7,
  title: "Drag me",
  type_key: "task",
  state_key: "ready",
  version: 1,
};

const column: ColumnWithCards = {
  column: {
    key: "implementation",
    label: "Implementation",
    state_keys: ["implementation"],
    position: 1,
    wip_limit: null,
  },
  cards: [card],
  wip_usage: 1,
  wip_limit: null,
  over_limit: false,
};

function createDataTransfer() {
  const store = new Map<string, string>();
  return {
    setData: (key: string, value: string) => store.set(key, value),
    getData: (key: string) => store.get(key) ?? "",
    effectAllowed: "",
    dropEffect: "",
  };
}

function DragHarness({ onDrop }: { onDrop: (cardId: string, columnKey: string) => void }) {
  const [draggingCardId, setDraggingCardId] = useState<string | null>(null);
  return (
    <BoardColumn
      column={column}
      dragOver={draggingCardId !== null}
      onDragOver={(event) => event.preventDefault()}
      onDragLeave={noop}
      onDrop={(target) => onDrop(draggingCardId ?? "", target.column.key)}
    >
      <BoardCard
        card={card}
        nameById={nameById}
        dragging={draggingCardId === card.id}
        onOpen={noop}
        onDragStart={(event, cardId) => {
          setDraggingCardId(cardId);
          event.dataTransfer.setData("text/plain", cardId);
        }}
        onDragEnd={() => setDraggingCardId(null)}
        onKeyboardMove={noop}
        onCancel={noop} onQuickEdit={noop}
      />
    </BoardColumn>
  );
}

describe("board drag and drop", () => {
  it("drags a card and drops it on another column", () => {
    const onDrop = vi.fn();
    render(<DragHarness onDrop={onDrop} />);
    const dataTransfer = createDataTransfer();
    const cardElement = screen.getByRole("button", { name: /Task #7/ });
    const columnElement = screen.getByRole("region", { name: /Implementation column/ });

    fireEvent.dragStart(cardElement, { dataTransfer });
    fireEvent.dragOver(columnElement, { dataTransfer });
    fireEvent.drop(columnElement, { dataTransfer });

    expect(dataTransfer.getData("text/plain")).toBe("task-a");
    expect(onDrop).toHaveBeenCalledWith("task-a", "implementation");
  });
});
