import { useState } from "react";
import { render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { MemoryRouter } from "react-router-dom";
import { beforeEach, describe, expect, it, vi } from "vitest";
import { Drawer } from "@/components/ui/Drawer";

vi.mock("@/lib/api", async (importOriginal) => ({
  ...(await importOriginal<typeof import("@/lib/api")>()),
  listCycles: vi.fn(async () => [{ id: "c1", name: "Sprint 1" }]),
  getBoardVelocity: vi.fn(async () => ({ board_id: "b1", average: 0, cycles: [] })),
  getCycleBurndown: vi.fn(async () => ({ cycle_id: "c1", committed: 0, completed: 0, points: [] })),
  listCycleTasks: vi.fn(),
}));

import { listCycleTasks } from "@/lib/api";
import { CyclePanel } from "../CyclePanel";

const serve = (...ids: string[]) =>
  vi.mocked(listCycleTasks).mockResolvedValue(
    ids.map((id, i) => ({ id, number: i + 1, title: `Card ${id}`, state_key: "ready" })) as never,
  );

/** The board: it owns the drawer, which its own cards open too. */
function Board() {
  const [openId, setOpenId] = useState<string | null>(null);
  return (
    <>
      <CyclePanel boardId="b1" cards={[]} openTaskId={openId} onOpenCard={setOpenId} />
      <button type="button" onClick={() => setOpenId("b")}>Board card b</button>
      {openId ? (
        <Drawer open onClose={() => setOpenId(null)} title={`Task ${openId}`}>
          <button type="button">Inside</button>
        </Drawer>
      ) : null}
    </>
  );
}

async function openPanel() {
  render(
    <MemoryRouter initialEntries={["/workspaces/w1/boards/b1?q=login"]}>
      <Board />
    </MemoryRouter>,
  );
  await userEvent.click(screen.getByRole("button", { name: /Cycles/ }));
  await screen.findByText(/Card b$/);
}

const link = (name = "#2 Card b") => screen.getByRole("link", { name });
const closePanel = () => userEvent.click(screen.getByRole("button", { name: "Close panel" }));

describe("opening cards from the cycle panel", () => {
  beforeEach(() => {
    serve("a", "b", "c");
  });

  it("opens from the keyboard and returns focus to the title", async () => {
    await openPanel();
    expect(link().getAttribute("href")).toBe("/workspaces/w1/boards/b1?q=login&task=b");
    link().focus();
    await userEvent.keyboard("{Enter}");
    expect(screen.getByRole("dialog", { name: "Task b" })).toBeTruthy();
    await closePanel();
    expect(document.activeElement).toBe(link());
  });

  it("moves focus to the next card when the card left the cycle", async () => {
    await openPanel();
    await userEvent.click(link());
    serve("a", "c");
    await closePanel();
    await waitFor(() => expect(screen.queryByText(/Card b$/)).toBeNull());
    expect(document.activeElement).toBe(link("#2 Card c"));
  });

  it("moves focus to the heading when the cycle is empty", async () => {
    await openPanel();
    await userEvent.click(link());
    serve();
    await closePanel();
    await screen.findByText("No cards in this cycle.");
    await waitFor(() => expect(document.activeElement).toBe(screen.getByRole("heading", { name: "Cards in cycle" })));
  });

  it("leaves focus alone when the board opened the same card", async () => {
    await openPanel();
    await userEvent.click(link());
    await closePanel();
    const card = screen.getByRole("button", { name: "Board card b" });
    await userEvent.click(card);
    await closePanel();
    expect(document.activeElement).toBe(card);
  });
});
