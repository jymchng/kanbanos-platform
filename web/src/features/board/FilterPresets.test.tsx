import { render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { describe, expect, it, vi } from "vitest";
import { FilterPresets, visiblePresets } from "./FilterPresets";
import type { BoardViewOption } from "./useBoardSavedViews";

function view(overrides: Partial<BoardViewOption> = {}): BoardViewOption {
  return {
    id: "view-1",
    name: "High priority bugs",
    filters: { text: "", typeKeys: ["bug"], priorities: ["high"], assigneeIds: [], componentIds: [], fixVersionIds: [], tags: [], cancelled: "any" },
    source: "api",
    ownerId: "me",
    sharing: "private",
    isOwn: true,
    createdAt: "2026-01-01T00:00:00Z",
    ...overrides,
  };
}

describe("FilterPresets", () => {
  it("applies a preset with one click", async () => {
    const user = userEvent.setup();
    const onApply = vi.fn();
    const preset = view();
    render(<FilterPresets views={[preset]} activeViewId={null} onApply={onApply} onRemove={vi.fn()} />);

    await user.click(screen.getByRole("button", { name: "High priority bugs" }));
    expect(onApply).toHaveBeenCalledWith(preset);
  });

  it("marks the active preset and marks shared presets read-only", () => {
    const mine = view();
    const shared = view({ id: "view-2", name: "Team triage", isOwn: false, ownerId: "other", sharing: "workspace" });
    render(<FilterPresets views={[mine, shared]} activeViewId="view-1" onApply={vi.fn()} onRemove={vi.fn()} />);

    expect(screen.getByRole("button", { name: "High priority bugs" }).getAttribute("aria-pressed")).toBe("true");
    expect(screen.getByRole("button", { name: /^Team triage/ }).getAttribute("aria-pressed")).toBe("false");
    expect(screen.queryByRole("button", { name: "Remove preset Team triage" })).toBeNull();
    expect(screen.getByRole("button", { name: "Remove preset High priority bugs" })).toBeTruthy();
  });

  it("removes an owned preset from its × button", async () => {
    const user = userEvent.setup();
    const onRemove = vi.fn();
    const preset = view();
    render(<FilterPresets views={[preset]} activeViewId={null} onApply={vi.fn()} onRemove={onRemove} />);

    await user.click(screen.getByRole("button", { name: "Remove preset High priority bugs" }));
    expect(onRemove).toHaveBeenCalledWith(preset);
  });

  it("keeps the strip short and points at the picker for the rest", () => {
    const views = [view({ id: "1", name: "One" }), view({ id: "2", name: "Two" }), view({ id: "3", name: "Three" })];
    expect(visiblePresets(views, 2).map((entry) => entry.name)).toEqual(["One", "Two"]);
    render(<FilterPresets views={views} activeViewId={null} onApply={vi.fn()} onRemove={vi.fn()} max={2} />);
    expect(screen.getByText("+1 more in Views")).toBeTruthy();
  });

  it("renders nothing when there are no presets", () => {
    const { container } = render(
      <FilterPresets views={[]} activeViewId={null} onApply={vi.fn()} onRemove={vi.fn()} />,
    );
    expect(container.innerHTML).toBe("");
  });
});
