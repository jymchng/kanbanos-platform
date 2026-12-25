import type { ReactNode } from "react";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act, renderHook, waitFor } from "@testing-library/react";
import { beforeEach, describe, expect, it, vi } from "vitest";
import type { BoardSnapshot, Card, Task } from "@/lib/api";

vi.mock("@/lib/api", async (importOriginal) => {
  const actual = await importOriginal<typeof import("@/lib/api")>();
  return { ...actual, transitionTask: vi.fn() };
});

import { ApiError, transitionTask } from "@/lib/api";
import { snapshotKey } from "../useRescheduleCard";
import { MoveCardInput, useMoveCard } from "../useMoveCard";

const card: Card = {
  id: "task-a",
  number: 7,
  title: "Move me",
  type_key: "task",
  state_key: "ready",
  version: 3,
};

const input: MoveCardInput = {
  taskId: card.id,
  cardNumber: card.number,
  transitionKey: "start-work",
  toState: "implementation",
  targetLabel: "Implementation",
};

function boardSnapshot(): BoardSnapshot {
  return {
    columns: [
      {
        column: { key: "ready", label: "Ready", state_keys: ["ready"], position: 0 },
        cards: [card],
        wip_usage: 1,
        wip_limit: 2,
        over_limit: false,
      },
      {
        column: { key: "implementation", label: "Implementation", state_keys: ["implementation"], position: 1 },
        cards: [],
        wip_usage: 0,
        wip_limit: 1,
        over_limit: false,
      },
    ],
  } as unknown as BoardSnapshot;
}

function setup() {
  const client = new QueryClient();
  client.setQueryData(snapshotKey("b1"), boardSnapshot());
  const onMoved = vi.fn();
  const onFailed = vi.fn();
  const wrapper = ({ children }: { children: ReactNode }) => (
    <QueryClientProvider client={client}>{children}</QueryClientProvider>
  );
  const { result } = renderHook(() => useMoveCard({ boardId: "b1", onMoved, onFailed }), { wrapper });
  const snapshot = () => client.getQueryData<BoardSnapshot>(snapshotKey("b1"))!;
  const column = (key: string) => snapshot().columns.find((item) => item.column.key === key)!;
  const cardIn = (key: string) => column(key).cards.find((item) => item.id === card.id);
  return { client, result, column, cardIn, onMoved, onFailed };
}

describe("useMoveCard", () => {
  beforeEach(() => vi.clearAllMocks());

  it("marks the moved card's details stale, so opening it does not show the old state", async () => {
    vi.mocked(transitionTask).mockResolvedValue({ ...card, state_key: "implementation", version: 4 } as unknown as Task);
    const { client, result } = setup();
    client.setQueryData(["task", card.id], card);
    client.setQueryData(["task", "other"], card);

    act(() => result.current.mutate(input));

    await waitFor(() => expect(client.getQueryState(["task", card.id])?.isInvalidated).toBe(true));
    expect(client.getQueryState(["task", "other"])?.isInvalidated).toBe(false);
  });

  it("moves the card optimistically and reconciles the server version", async () => {
    let resolve!: (task: Task) => void;
    vi.mocked(transitionTask).mockImplementation(
      () => new Promise((done) => (resolve = done)),
    );
    const { result, column, cardIn, onMoved, onFailed } = setup();

    act(() => result.current.mutate(input));
    await waitFor(() => expect(cardIn("implementation")).toMatchObject({ id: card.id, state_key: "implementation" }));
    expect(column("ready").cards).toHaveLength(0);
    expect(column("implementation").wip_usage).toBe(1);
    expect(cardIn("implementation")?.version).toBe(card.version);

    act(() => resolve({ id: card.id, number: 7, state_key: "implementation", version: 4 } as Task));
    await waitFor(() => expect(onMoved).toHaveBeenCalledWith(input));
    expect(cardIn("implementation")?.version).toBe(4);
    expect(onFailed).not.toHaveBeenCalled();
  });

  it("rolls the card back and reports an API failure", async () => {
    vi.mocked(transitionTask).mockRejectedValue(new ApiError("boom", "internal_error", 500));
    const { client, result, column, cardIn, onFailed } = setup();

    act(() => result.current.mutate(input));
    await waitFor(() => expect(onFailed).toHaveBeenCalledTimes(1));

    expect(onFailed.mock.calls[0][0]).toBe("Move of #7 reverted: boom");
    expect(cardIn("ready")).toMatchObject({ id: card.id, state_key: "ready" });
    expect(cardIn("implementation")).toBeUndefined();
    expect(column("ready").wip_usage).toBe(1);
    expect(column("implementation").wip_usage).toBe(0);
    await waitFor(() => expect(client.getQueryState(snapshotKey("b1"))?.isInvalidated).toBe(true));
  });

  it("rolls back and explains a conflict", async () => {
    vi.mocked(transitionTask).mockRejectedValue(new ApiError("stale", "concurrency_conflict", 409));
    const { client, result, cardIn, onFailed } = setup();

    act(() => result.current.mutate(input));
    await waitFor(() => expect(onFailed).toHaveBeenCalledTimes(1));

    expect(onFailed.mock.calls[0][0]).toMatch(/#7 reverted: someone else changed this card/);
    expect(cardIn("ready")).toMatchObject({ id: card.id, state_key: "ready" });
    expect(cardIn("implementation")).toBeUndefined();
    await waitFor(() => expect(client.getQueryState(snapshotKey("b1"))?.isInvalidated).toBe(true));
  });
});

describe("useMoveCard with a filtered answer", () => {
  it("moves a card the board has not loaded, and restores it on failure", async () => {
    let reject!: (error: Error) => void;
    vi.mocked(transitionTask).mockImplementation(() => new Promise((_done, fail) => (reject = fail)));
    const { client, result, onFailed } = setup();
    const filteredKey = [...snapshotKey("b1"), "filtered", "{}"];
    client.setQueryData(filteredKey, boardSnapshot());
    client.setQueryData<BoardSnapshot>(snapshotKey("b1"), (board) => ({
      ...board!,
      columns: board!.columns.map((column) => ({ ...column, cards: [] })),
    }));
    const found = () => client.getQueryData<BoardSnapshot>(filteredKey)!.columns.map((column) => column.cards.length);

    act(() => result.current.mutate(input));
    await waitFor(() => expect(found()).toEqual([0, 1]));
    act(() => reject(new ApiError("not allowed", "forbidden", 403)));
    await waitFor(() => expect(onFailed).toHaveBeenCalled());
    expect(found()).toEqual([1, 0]);
  });
});
