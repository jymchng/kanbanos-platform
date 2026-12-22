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
import { snapshotKey } from "../useRescheduleCard";
import { useQuickEditCard } from "../useQuickEditCard";

const card: Card = {
  id: "task-a",
  number: 7,
  title: "Old title",
  type_key: "task",
  state_key: "ready",
  version: 3,
  priority: "high",
  due_date: "2026-12-01T12:00:00Z",
};

function setup() {
  const client = new QueryClient();
  client.setQueryData(snapshotKey("b1"), {
    columns: [{ column: { key: "ready", label: "Ready", state_keys: ["ready"], position: 0 }, cards: [card] }],
  } as unknown as BoardSnapshot);
  const onSaved = vi.fn();
  const onFailed = vi.fn();
  const wrapper = ({ children }: { children: ReactNode }) => (
    <QueryClientProvider client={client}>{children}</QueryClientProvider>
  );
  const { result } = renderHook(() => useQuickEditCard({ boardId: "b1", onSaved, onFailed }), { wrapper });
  const cached = () => client.getQueryData<BoardSnapshot>(snapshotKey("b1"))!.columns[0].cards[0];
  return { client, result, cached, onSaved, onFailed };
}

describe("useQuickEditCard", () => {
  beforeEach(() => vi.clearAllMocks());

  it("patches the card optimistically and stores the server version", async () => {
    let resolve: (task: Task) => void = () => {};
    vi.mocked(updateTask).mockImplementation(
      () => new Promise((done) => { resolve = done; }),
    );
    const { result, cached, onSaved } = setup();

    act(() => result.current.mutate({ card, patch: { title: "New title", priority: "medium" } }));
    await waitFor(() => expect(cached().title).toBe("New title"));
    expect(cached().priority).toBe("medium");
    expect(vi.mocked(updateTask).mock.calls[0][2]).toBe(3);

    act(() => resolve({ id: card.id, version: 4 } as Task));
    await waitFor(() => expect(onSaved).toHaveBeenCalledTimes(1));
    expect(cached().version).toBe(4);
  });

  it("rolls the edited fields back and explains a version conflict", async () => {
    vi.mocked(updateTask).mockRejectedValue(new ApiError("stale", "concurrency_conflict", 409));
    const { client, result, cached, onFailed } = setup();

    act(() => result.current.mutate({ card, patch: { title: "New title", due_date: "2026-12-31T00:00:00Z" } }));
    await waitFor(() => expect(onFailed).toHaveBeenCalledTimes(1));

    expect(onFailed.mock.calls[0][0]).toMatch(/#7 reverted: someone else changed this card/);
    expect(cached()).toMatchObject({
      title: card.title,
      priority: card.priority,
      due_date: card.due_date,
      version: card.version,
    });
    await waitFor(() => expect(client.getQueryState(snapshotKey("b1"))?.isInvalidated).toBe(true));
  });
});
