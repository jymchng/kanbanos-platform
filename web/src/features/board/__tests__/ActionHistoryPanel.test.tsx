import { render, screen } from "@testing-library/react";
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
    render(<ActionHistoryPanel entries={entries} onClear={() => {}} onOpenCard={() => {}} />);

    await user.selectOptions(screen.getByLabelText("Filter history by kind"), "bulk");
    await user.selectOptions(screen.getByLabelText("Filter history by conflicts"), "with");
    await user.type(screen.getByLabelText("Search history"), "payment");

    expect(screen.getByText("Bulk moved cards")).toBeTruthy();
    expect(screen.queryByText("Inline edit #7")).toBeNull();

    await user.type(screen.getByLabelText("Search history"), "zzz");
    expect(screen.getByText("No history entries match these filters.")).toBeTruthy();
  });

  it("opens the affected card by id even when no board row is mounted", async () => {
    const user = userEvent.setup();
    const onOpenCard = vi.fn();
    render(<ActionHistoryPanel entries={entries} onClear={() => {}} onOpenCard={onOpenCard} />);

    expect(document.querySelector('[data-card-id="task-42"]')).toBeNull();
    await user.click(screen.getByRole("button", { name: "Open card #42" }));
    expect(onOpenCard).toHaveBeenCalledWith("task-42");
  });
});
