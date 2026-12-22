import type { ReactNode } from "react";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act, renderHook, waitFor } from "@testing-library/react";
import { beforeEach, describe, expect, it, vi } from "vitest";
import type { BoardSnapshot, Card, Task } from "@/lib/api";

vi.mock("@/lib/api", async (importOriginal) => {
  const actual = await importOriginal<typeof import("@/lib/api")>();
  return { ...actual, updateTask: vi.fn() };
});

import { ApiError, updateTask } from "@/lib/api";
import { snapshotKey, useRescheduleCard } from "../useRescheduleCard";

const card: Card = {
  id: "task-a",
  number: 7,
  title: "Move me",
  type_key: "task",
  state_key: "ready",
  version: 3,
  due_date: "2026-12-01T12:00:00Z",
};

function setup() {
  const client = new QueryClient();
  client.setQueryData(snapshotKey("b1"), {
    columns: [{ column: { key: "ready", label: "Ready", state_keys: ["ready"], position: 0 }, cards: [card] }],
  } as unknown as BoardSnapshot);
  const onMoved = vi.fn();
  const onFailed = vi.fn();
  const wrapper = ({ children }: { children: ReactNode }) => (
    <QueryClientProvider client={client}>{children}</QueryClientProvider>
  );
  const { result } = renderHook(() => useRescheduleCard({ boardId: "b1", onMoved, onFailed }), { wrapper });
  const cached = () => client.getQueryData<BoardSnapshot>(snapshotKey("b1"))!.columns[0].cards[0];
  return { client, result, cached, onMoved, onFailed };
}

describe("useRescheduleCard", () => {
  beforeEach(() => vi.clearAllMocks());

  it("sends the version of the previous response on quick consecutive moves", async () => {
    const release: Array<() => void> = [];
    vi.mocked(updateTask).mockImplementation(
      (_id, _input, version) =>
        new Promise((resolve) => release.push(() => resolve({ id: card.id, version: version + 1 } as Task))),
    );
    const { result, cached, onMoved, onFailed } = setup();

    // Both moves start from the card as it was rendered, at version 3.
    act(() => {
      result.current.mutate({ card, dueDate: "2026-12-02T12:00:00Z" });
      result.current.mutate({ card, dueDate: "2026-12-03T12:00:00Z" });
    });
    await waitFor(() => expect(updateTask).toHaveBeenCalledTimes(1));
    await waitFor(() => expect(cached().due_date).toBe("2026-12-03T12:00:00Z"));

    act(() => release[0]());
    await waitFor(() => expect(updateTask).toHaveBeenCalledTimes(2));
    act(() => release[1]());
    await waitFor(() => expect(onMoved).toHaveBeenCalledTimes(2));

    expect(vi.mocked(updateTask).mock.calls.map((call) => call[2])).toEqual([3, 4]);
    expect(cached()).toMatchObject({ version: 5, due_date: "2026-12-03T12:00:00Z" });
    expect(onFailed).not.toHaveBeenCalled();
  });

  it("reverts the date, reloads the board and explains a conflict", async () => {
    vi.mocked(updateTask).mockRejectedValue(new ApiError("stale", "concurrency_conflict", 409));
    const { client, result, cached, onFailed } = setup();

    act(() => result.current.mutate({ card, dueDate: null }));
    await waitFor(() => expect(onFailed).toHaveBeenCalledTimes(1));

    expect(onFailed.mock.calls[0][0]).toMatch(/#7 reverted: someone else changed this card/);
    expect(cached().due_date).toBe(card.due_date);
    await waitFor(() => expect(client.getQueryState(snapshotKey("b1"))?.isInvalidated).toBe(true));
  });
});
