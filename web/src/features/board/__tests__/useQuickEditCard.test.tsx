import type { ReactNode } from "react";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act, renderHook, waitFor } from "@testing-library/react";
import { beforeEach, describe, expect, it, vi } from "vitest";
import type { BoardSnapshot, Card, Task } from "@/lib/api";

vi.mock("@/lib/api", async (importOriginal) => {
  const actual = await importOriginal<typeof import("@/lib/api")>();
  return { ...actual, updateTask: vi.fn(), getTask: vi.fn() };
});

import { ApiError, getTask, updateTask } from "@/lib/api";
import { patchCardInSnapshot, snapshotKey } from "../useRescheduleCard";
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

    act(() => result.current.edit.mutate({ card, patch: { title: "New title", priority: "medium" } }));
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

    act(() => result.current.edit.mutate({ card, patch: { title: "New title", due_date: "2026-12-31T00:00:00Z" } }));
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

describe("inline edit undo", () => {
  beforeEach(() => vi.clearAllMocks());

  it("restores the previous fields with the version the edit returned", async () => {
    vi.mocked(updateTask)
      .mockResolvedValueOnce({ id: card.id, version: 4 } as Task)
      .mockResolvedValueOnce({ id: card.id, version: 5 } as Task);
    const { result, cached } = setup();

    act(() => result.current.edit.mutate({ card, patch: { title: "New title", priority: "medium" } }));
    await waitFor(() => expect(result.current.undoOffer).not.toBeNull());

    act(() => result.current.undo());
    await waitFor(() => expect(vi.mocked(updateTask)).toHaveBeenCalledTimes(2));
    expect(vi.mocked(updateTask)).toHaveBeenNthCalledWith(
      2,
      card.id,
      { title: "Old title", priority: "high" },
      4,
    );
    await waitFor(() => expect(cached().title).toBe("Old title"));
    expect(cached().version).toBe(5);
    expect(result.current.undoOutcome).toMatchObject({ ok: true, reversed: ["title", "priority"] });
  });

  it("reports a field that changed again and still restores the others", async () => {
    vi.mocked(updateTask)
      .mockResolvedValueOnce({ id: card.id, version: 4 } as Task)
      .mockResolvedValueOnce({ id: card.id, version: 5 } as Task);
    const { client, result } = setup();

    act(() => result.current.edit.mutate({ card, patch: { title: "New title", priority: "medium" } }));
    await waitFor(() => expect(result.current.undoOffer).not.toBeNull());
    client.setQueryData<BoardSnapshot>(snapshotKey("b1"), (snapshot) =>
      snapshot ? patchCardInSnapshot(snapshot, card.id, { title: "Someone else" }) : snapshot,
    );

    act(() => result.current.undo());
    await waitFor(() => expect(result.current.undoOutcome).not.toBeNull());
    expect(result.current.undoOutcome?.conflicts).toEqual([
      { field: "title", reason: "changed since the edit" },
    ]);
    expect(result.current.undoOutcome?.reversed).toEqual(["priority"]);
    expect(vi.mocked(updateTask)).toHaveBeenNthCalledWith(2, card.id, { priority: "high" }, 4);
  });

  it("cannot undo twice", async () => {
    vi.mocked(updateTask)
      .mockResolvedValueOnce({ id: card.id, version: 4 } as Task)
      .mockResolvedValue({ id: card.id, version: 5 } as Task);
    const { result } = setup();

    act(() => result.current.edit.mutate({ card, patch: { title: "New title" } }));
    await waitFor(() => expect(result.current.undoOffer).not.toBeNull());

    act(() => {
      result.current.undo();
      result.current.undo();
    });
    await waitFor(() => expect(result.current.undoOutcome).not.toBeNull());
    expect(vi.mocked(updateTask)).toHaveBeenCalledTimes(2);
  });

  it("refuses an expired offer", async () => {
    vi.mocked(updateTask).mockResolvedValueOnce({ id: card.id, version: 4 } as Task);
    const now = vi.spyOn(Date, "now");
    const { result } = setup();

    act(() => result.current.edit.mutate({ card, patch: { title: "New title" } }));
    await waitFor(() => expect(result.current.undoOffer).not.toBeNull());
    now.mockReturnValue((result.current.undoOffer?.expiresAt ?? 0) + 1);

    act(() => result.current.undo());
    expect(vi.mocked(updateTask)).toHaveBeenCalledTimes(1);
    now.mockRestore();
  });
});

describe("inline edit redo", () => {
  beforeEach(() => vi.clearAllMocks());

  async function editAndUndo(result: ReturnType<typeof setup>["result"]) {
    act(() => result.current.edit.mutate({ card, patch: { title: "New title", priority: "medium" } }));
    await waitFor(() => expect(result.current.undoOffer).not.toBeNull());
    act(() => result.current.undo());
    await waitFor(() => expect(result.current.redoOffer).not.toBeNull());
  }

  it("reapplies the edit with the version read after the undo", async () => {
    vi.mocked(updateTask)
      .mockResolvedValueOnce({ id: card.id, version: 4 } as Task)
      .mockResolvedValueOnce({ id: card.id, version: 5 } as Task)
      .mockResolvedValueOnce({ id: card.id, version: 6 } as Task);
    vi.mocked(getTask).mockResolvedValue({ ...card, title: "Old title", priority: "high", version: 5 } as Task);
    const { result, cached } = setup();
    await editAndUndo(result);

    act(() => result.current.redo());
    await waitFor(() => expect(vi.mocked(updateTask)).toHaveBeenCalledTimes(3));
    expect(vi.mocked(updateTask)).toHaveBeenNthCalledWith(
      3,
      card.id,
      { title: "New title", priority: "medium" },
      5,
    );
    await waitFor(() => expect(cached().title).toBe("New title"));
    expect(result.current.redoOutcome).toMatchObject({ ok: true, reversed: ["title", "priority"] });
  });

  it("skips a field changed since the undo but reapplies the rest", async () => {
    vi.mocked(updateTask)
      .mockResolvedValueOnce({ id: card.id, version: 4 } as Task)
      .mockResolvedValueOnce({ id: card.id, version: 5 } as Task)
      .mockResolvedValueOnce({ id: card.id, version: 6 } as Task);
    vi.mocked(getTask).mockResolvedValue({ ...card, title: "Someone else", priority: "high", version: 5 } as Task);
    const { result } = setup();
    await editAndUndo(result);

    act(() => result.current.redo());
    await waitFor(() => expect(result.current.redoOutcome).not.toBeNull());
    expect(result.current.redoOutcome?.conflicts).toEqual([{ field: "title", reason: "changed since the undo" }]);
    expect(result.current.redoOutcome?.reversed).toEqual(["priority"]);
    expect(vi.mocked(updateTask)).toHaveBeenNthCalledWith(3, card.id, { priority: "medium" }, 5);
  });

  it("reports a server conflict during redo", async () => {
    vi.mocked(updateTask)
      .mockResolvedValueOnce({ id: card.id, version: 4 } as Task)
      .mockResolvedValueOnce({ id: card.id, version: 5 } as Task)
      .mockRejectedValueOnce(new ApiError("stale", "concurrency_conflict", 409));
    vi.mocked(getTask).mockResolvedValue({ ...card, title: "Old title", priority: "high", version: 5 } as Task);
    const { result } = setup();
    await editAndUndo(result);

    act(() => result.current.redo());
    await waitFor(() => expect(result.current.redoOutcome).not.toBeNull());
    expect(result.current.redoOutcome?.ok).toBe(false);
    expect(result.current.redoOutcome?.conflicts.map((conflict) => conflict.field)).toEqual(["title", "priority"]);
    expect(result.current.redoOutcome?.conflicts[0].reason).toContain("version conflict");
  });
});
