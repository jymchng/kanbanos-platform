import { fireEvent, render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { describe, expect, it, vi } from "vitest";
import { ActionHistoryPanel } from "../ActionHistoryPanel";
import { makeHistoryEntry } from "../actionHistory";

const entries = [
  {
    ...makeHistoryEntry("bulk", "Bulk moved cards", [{ id: "task-42", number: 42, title: "Payment retry" }], 30),
    conflicts: 1,
  },
  {
    ...makeHistoryEntry("inline", "Inline edit #7", [{ id: "task-7", number: 7, title: "Login" }], 20),
    conflicts: 0,
  },
];

describe("ActionHistoryPanel", () => {
  it("combines kind, conflict and search filters", async () => {
    const user = userEvent.setup();
    render(<ActionHistoryPanel entries={entries} onClear={() => {}} onRemove={() => {}} onOpenCard={() => {}} />);

    await user.selectOptions(screen.getByLabelText("Filter history by kind"), "bulk");
    await user.selectOptions(screen.getByLabelText("Filter history by conflicts"), "with");
    await user.type(screen.getByLabelText("Search history"), "payment");

    expect(screen.getByText("Bulk moved cards")).toBeTruthy();
    expect(screen.queryByText("Inline edit #7")).toBeNull();

    await user.type(screen.getByLabelText("Search history"), "zzz");
    expect(screen.getByText("No history entries match these filters.")).toBeTruthy();
  });

  it("navigates rows with the keyboard and clears entries with confirmation", async () => {
    const onOpenCard = vi.fn();
    const onRemove = vi.fn();
    const onClear = vi.fn();
    render(
      <ActionHistoryPanel
        entries={entries}
        onClear={onClear}
        onRemove={onRemove}
        onOpenCard={onOpenCard}
      />,
    );
    const row = (label: string) => screen.getByText(label).closest("li") as HTMLLIElement;
    const first = row("Bulk moved cards");
    const second = row("Inline edit #7");

    first.focus();
    fireEvent.keyDown(first, { key: "ArrowDown" });
    expect(document.activeElement).toBe(second);
    fireEvent.keyDown(second, { key: "Home" });
    expect(document.activeElement).toBe(first);
    fireEvent.keyDown(first, { key: "End" });
    expect(document.activeElement).toBe(second);
    fireEvent.keyDown(second, { key: "ArrowUp" });
    expect(document.activeElement).toBe(first);

    fireEvent.keyDown(first, { key: "Enter" });
    expect(onOpenCard).toHaveBeenCalledWith("task-42");
    fireEvent.keyDown(first, { key: "Delete" });
    expect(onRemove).not.toHaveBeenCalled();
    fireEvent.click(screen.getByRole("button", { name: "Remove" }));
    expect(onRemove).toHaveBeenCalledWith(entries[0].id);

    // The shortcut handler lives on the rows, so the search field keeps its keys.
    const search = screen.getByLabelText("Search history");
    search.focus();
    fireEvent.keyDown(search, { key: "ArrowDown" });
    expect(document.activeElement).toBe(search);

    fireEvent.click(screen.getByRole("button", { name: "Clear all" }));
    expect(onClear).not.toHaveBeenCalled();
    fireEvent.click(screen.getByRole("button", { name: "Confirm" }));
    expect(onClear).toHaveBeenCalledTimes(1);
  });

  it("does not run row shortcuts from a card button", () => {
    const onOpenCard = vi.fn();
    const onRemove = vi.fn();
    render(
      <ActionHistoryPanel
        entries={entries}
        onClear={() => {}}
        onRemove={onRemove}
        onOpenCard={onOpenCard}
      />,
    );
    const button = screen.getByRole("button", { name: "Open card #42" });
    button.focus();
    fireEvent.keyDown(button, { key: "Enter" });
    fireEvent.keyDown(button, { key: "Delete" });
    expect(onOpenCard).not.toHaveBeenCalled();
    expect(onRemove).not.toHaveBeenCalled();
    expect(screen.queryByText("Remove?")).toBeNull();
  });

  it("opens the affected card by id even when no board row is mounted", async () => {
    const user = userEvent.setup();
    const onOpenCard = vi.fn();
    render(<ActionHistoryPanel entries={entries} onClear={() => {}} onRemove={() => {}} onOpenCard={onOpenCard} />);

    expect(document.querySelector('[data-card-id="task-42"]')).toBeNull();
    await user.click(screen.getByRole("button", { name: "Open card #42" }));
    expect(onOpenCard).toHaveBeenCalledWith("task-42");
  });
});
