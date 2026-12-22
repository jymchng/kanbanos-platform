import { render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { describe, expect, it } from "vitest";
import type { BoardExportDocument } from "@/lib/api";
import { buildDiffRows, groupDiffRows, TemplateDiffViewer, type DiffRow } from "./TemplateDiffViewer";
import { upgradeTemplateDocument } from "./templateUpgrade";

const document: BoardExportDocument = {
  format: "kanbanos.board/v1",
  board: {
    key: "delivery",
    name: "Delivery",
    workflow_key: "software_dev",
    columns: [
      {
        key: "backlog",
        label: "Backlog",
        state_keys: ["backlog"],
        stateKeys: ["backlog"],
        legacy_column: "old",
      } as never,
    ],
    swimlanes_mode: "assignee",
    legacy_board: true,
  } as never,
  saved_views: [{ name: "Mine", view_type: "kanban", config: { version: 1, filters: {} }, sharing: "private" }],
};

function activePath(container: HTMLElement): string | null {
  return container.querySelector("[data-path][class*='ring-indigo']")?.getAttribute("data-path") ?? null;
}

describe("TemplateDiffViewer navigation", () => {
  it("moves between changes and wraps with previous", async () => {
    const user = userEvent.setup();
    const { container } = render(<TemplateDiffViewer document={document} />);

    const next = screen.getByRole("button", { name: "Next change" });
    const previous = screen.getByRole("button", { name: "Previous change" });
    const total = Number(screen.getByText(/0 \/ (\d+)/).textContent?.split("/")[1]?.trim());
    expect(total).toBeGreaterThan(2);

    await user.click(next);
    expect(screen.getByText(`1 / ${total}`)).toBeTruthy();
    const first = activePath(container);
    expect(first).toBeTruthy();

    await user.click(next);
    expect(screen.getByText(`2 / ${total}`)).toBeTruthy();
    const second = activePath(container);
    expect(second).toBeTruthy();
    expect(second).not.toBe(first);

    await user.click(previous);
    expect(screen.getByText(`1 / ${total}`)).toBeTruthy();
    expect(activePath(container)).toBe(first);

    await user.click(previous);
    expect(screen.getByText(`${total} / ${total}`)).toBeTruthy();
  });

  it("renders renamed, dropped and missing changes at their exact paths", () => {
    const rows = buildDiffRows(document, upgradeTemplateDocument(document));
    for (const path of [
      "board.columns[0].stateKeys",
      "board.columns[0].legacy_column",
      "board.swimlanes_mode",
      "format_version",
    ]) {
      expect(rows.some((row) => row.path === path)).toBe(true);
    }
    const { container } = render(<TemplateDiffViewer document={document} />);
    expect(container.querySelector('[data-path="board.columns[0].stateKeys"]')).toBeTruthy();
  });

  it("filters rows by JSON path and shows the no-match state", async () => {
    const user = userEvent.setup();
    render(<TemplateDiffViewer document={document} />);

    const search = screen.getByRole("textbox", { name: "Search JSON paths" });
    await user.type(search, "swimlanes");
    expect(screen.getByText(/2 paths/)).toBeTruthy();
    expect(screen.getByText("board.swimlanes_mode")).toBeTruthy();
    expect(screen.getByText("board.swimlanes.mode")).toBeTruthy();

    await user.clear(search);
    await user.type(search, "no-such-path");
    expect(screen.getByText(/No JSON path matches/)).toBeTruthy();
  });

  it("collapses long unchanged runs and expands them on request", () => {
    const rows: DiffRow[] = [
      { path: "a", left: "1", right: "1", state: "unchanged" },
      { path: "b", left: "2", right: "2", state: "unchanged" },
      { path: "c", left: "3", right: "3", state: "unchanged" },
      { path: "d", left: "4", right: "5", state: "changed" },
    ];
    const collapsed = groupDiffRows(rows, new Set());
    expect(collapsed[0].kind).toBe("group");
    expect(collapsed[1].kind).toBe("row");

    const expanded = groupDiffRows(rows, new Set(["group:a..c"]));
    expect(expanded.slice(0, 3).every((item) => item.kind === "row")).toBe(true);
  });
});
