import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { fireEvent, render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { beforeEach, describe, expect, it, vi } from "vitest";
import type { Page, Task } from "@/lib/api";
import { CardSearchPalette } from "../CardSearchPalette";
import type { CommandItem } from "../commandPalette";

vi.mock("@/lib/api", async (importOriginal) => ({
  ...(await importOriginal<typeof import("@/lib/api")>()),
  listTasks: vi.fn(),
}));
import { listTasks } from "@/lib/api";

const found = (...tasks: Array<Partial<Task>>) => ({ items: tasks, total: tasks.length }) as unknown as Page<Task>;
const login = { id: "t9", number: 9, title: "Fix login", state_key: "ready", triage_state: "accepted" };
const onOpenCard = vi.fn();
const onClose = vi.fn();

function show(items: CommandItem[] = []) {
  render(
    <QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}>
      <CardSearchPalette
        open
        onClose={onClose}
        items={items}
        workspaceId="w1"
        cardsLabel="Tasks"
        onOpenCard={onOpenCard}
      />
    </QueryClientProvider>,
  );
  return screen.getByRole("combobox", { name: "Command search" });
}

describe("CardSearchPalette", () => {
  beforeEach(() => {
    vi.mocked(listTasks).mockReset().mockResolvedValue(found(login));
    onOpenCard.mockReset();
    onClose.mockReset();
  });

  it("finds a card on the server, once per pause in typing, and opens it with Enter", async () => {
    const input = show();
    expect(listTasks).not.toHaveBeenCalled();
    await userEvent.type(input, "login");
    await screen.findByRole("option", { name: /#9 Fix login/ });
    expect(listTasks).toHaveBeenCalledTimes(1);
    expect(vi.mocked(listTasks).mock.calls[0][0]).toEqual({ workspace_id: "w1", find: "login", limit: 8 });
    await userEvent.keyboard("{Enter}");
    expect(onOpenCard).toHaveBeenCalledWith(login);
    expect(onClose).toHaveBeenCalled();
  });

  it("does not offer cards of the previous text", async () => {
    const input = show();
    fireEvent.change(input, { target: { value: "login" } });
    await screen.findByRole("option", { name: /#9/ });
    vi.mocked(listTasks).mockReturnValue(new Promise(() => {}));
    fireEvent.change(input, { target: { value: "logout" } });
    expect(screen.queryByRole("option")).toBeNull();
    expect(screen.getByText("Searching…")).toBeTruthy();
    expect(screen.queryByText("Nothing found.")).toBeNull();
  });

  it("tells a failed search from an empty one, and retries", async () => {
    vi.mocked(listTasks).mockRejectedValueOnce(new Error("down"));
    const input = show();
    fireEvent.change(input, { target: { value: "login" } });
    expect((await screen.findByRole("alert")).textContent).toContain("The search failed.");
    expect(screen.queryByText("Nothing found.")).toBeNull();
    vi.mocked(listTasks).mockResolvedValueOnce(found());
    await userEvent.click(screen.getByRole("button", { name: "Retry" }));
    expect(await screen.findByText("Nothing found.")).toBeTruthy();
  });

  it("lists commands that contain the text first, then cards, then loose matches", async () => {
    const item = (id: string, label: string, group: string): CommandItem => ({ id, label, group, run: vi.fn() });
    const input = show([
      item("a", "Lots of green ink", "Actions"),
      item("b", "Login page", "Boards"),
      item("task:t9", "#9 Fix login", "Recently opened"),
    ]);
    vi.mocked(listTasks).mockResolvedValue(found(login, { ...login, id: "t8", number: 8, triage_state: "pending" }));
    fireEvent.change(input, { target: { value: "login" } });
    await screen.findByRole("option", { name: /#8/ });
    expect(screen.getAllByRole("option").map((option) => option.textContent)).toEqual([
      "Login page",
      "#9 Fix login",
      "#8 Fix loginin triage",
      "Lots of green ink",
    ]);
  });

  it("keeps the user's selection when cards arrive above it", async () => {
    const run = vi.fn();
    const input = show([
      { id: "a", label: "Lots of green ink", group: "Actions", run: vi.fn() },
      { id: "b", label: "Look at magic ink", group: "Actions", run },
    ]);
    fireEvent.change(input, { target: { value: "login" } });
    const before = screen.getAllByRole("option").findIndex((option) => option.textContent === "Look at magic ink");
    if (before !== 0) fireEvent.keyDown(input, { key: "ArrowDown" });
    else fireEvent.mouseMove(screen.getAllByRole("option")[1]);
    const chosen = screen.getByRole("option", { selected: true }).textContent;
    await screen.findByRole("option", { name: /#9/ });
    await waitFor(() => expect(screen.getByRole("option", { selected: true }).textContent).toBe(chosen));
  });
});
