import { act, render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, describe, expect, it } from "vitest";
import type { BoardExportDocument } from "@/lib/api";
import {
  buildDiffRows,
  diffFragmentURL,
  encodeDiffFragment,
  groupDiffRows,
  HighlightedText,
  parseDiffFragment,
  TemplateDiffViewer,
  type DiffRow,
} from "./TemplateDiffViewer";
import { upgradeTemplateDocument } from "./templateUpgrade";

const templateDocument: BoardExportDocument = {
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

afterEach(() => {
  window.location.hash = "";
});

describe("template diff fragments and highlighting", () => {
  it("round-trips a JSON path through a shareable fragment", () => {
    const path = "board.columns[0].state_keys";
    expect(encodeDiffFragment(path)).toContain(encodeURIComponent(path));
    expect(parseDiffFragment(encodeDiffFragment(path))).toBe(path);
    expect(parseDiffFragment("#other")).toBeNull();
    expect(parseDiffFragment("#template-diff=")).toBeNull();
    expect(parseDiffFragment("#template-diff=%E0%A4%A")).toBeNull();
    expect(diffFragmentURL(path, "http://localhost/workspaces/w/boards/b?x=1#old")).toBe(
      `http://localhost/workspaces/w/boards/b?x=1#template-diff=${encodeURIComponent(path)}`,
    );
  });

  it("highlights every case-insensitive match", () => {
    const { container } = render(<HighlightedText text="board.StateKeys.state_keys" query="state" />);
    const marks = Array.from(container.querySelectorAll("mark"));
    expect(marks.map((mark) => mark.textContent)).toEqual(["State", "state"]);
  });

  it("opens a deep link by expanding its section and focusing the row", async () => {
    window.location.hash = encodeDiffFragment("board.name");
    render(<TemplateDiffViewer document={templateDocument} />);

    const row = await waitFor(() => {
      const element = document.querySelector<HTMLElement>('[data-path="board.name"]');
      expect(element).toBeTruthy();
      return element!;
    });
    await waitFor(() => expect(document.activeElement).toBe(row));
  });

  it("follows a hash change while mounted", async () => {
    window.location.hash = encodeDiffFragment("board.name");
    render(<TemplateDiffViewer document={templateDocument} />);
    await waitFor(() => expect(document.activeElement?.getAttribute("data-path")).toBe("board.name"));

    act(() => {
      window.location.hash = encodeDiffFragment("board.columns[0].stateKeys");
      window.dispatchEvent(new Event("hashchange"));
    });
    await waitFor(() =>
      expect(document.activeElement?.getAttribute("data-path")).toBe("board.columns[0].stateKeys"),
    );
  });
});

describe("TemplateDiffViewer navigation", () => {
  it("moves between changes and wraps with previous", async () => {
    const user = userEvent.setup();
    const { container } = render(<TemplateDiffViewer document={templateDocument} />);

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
    const rows = buildDiffRows(templateDocument, upgradeTemplateDocument(templateDocument));
    for (const path of [
      "board.columns[0].stateKeys",
      "board.columns[0].legacy_column",
      "board.swimlanes_mode",
      "format_version",
    ]) {
      expect(rows.some((row) => row.path === path)).toBe(true);
    }
    const { container } = render(<TemplateDiffViewer document={templateDocument} />);
    expect(container.querySelector('[data-path="board.columns[0].stateKeys"]')).toBeTruthy();
  });

  it("filters rows by JSON path and shows the no-match state", async () => {
    const user = userEvent.setup();
    const { container } = render(<TemplateDiffViewer document={templateDocument} />);

    const search = screen.getByRole("textbox", { name: "Search JSON paths" });
    await user.type(search, "swimlanes");
    expect(screen.getByText(/2 paths/)).toBeTruthy();
    expect(container.querySelector('[data-path="board.swimlanes_mode"]')).toBeTruthy();
    expect(container.querySelector('[data-path="board.swimlanes.mode"]')).toBeTruthy();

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
