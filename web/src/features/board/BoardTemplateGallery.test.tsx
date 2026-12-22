import type { ComponentProps } from "react";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { beforeEach, describe, expect, it, vi } from "vitest";
import { BoardTemplateGallery } from "./BoardTemplateGallery";
import type { BoardTemplate } from "./templates";

const { importBoardConfig } = vi.hoisted(() => ({ importBoardConfig: vi.fn() }));

vi.mock("@/lib/api", async (importOriginal) => {
  const actual = await importOriginal<typeof import("@/lib/api")>();
  return { ...actual, importBoardConfig };
});

const template: BoardTemplate = {
  id: "template-1",
  name: "Delivery board",
  category: "Engineering",
  description: "A small delivery flow.",
  document: {
    format: "kanbanos.board/v1",
    board: {
      key: "delivery",
      name: "Delivery",
      workflow_key: "software_dev",
      columns: [
        { key: "backlog", label: "Backlog", state_keys: ["backlog"], position: 0 },
        { key: "done", label: "Done", state_keys: ["completed"], position: 1 },
      ],
      default_view: "kanban",
      allowed_views: ["kanban", "list"],
    },
    saved_views: [
      { name: "Urgent", view_type: "kanban", config: { version: 1, filters: { priorities: ["critical"] } } },
    ],
  },
};

function renderGallery(props: Partial<ComponentProps<typeof BoardTemplateGallery>> = {}) {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  return render(
    <QueryClientProvider client={client}>
      <BoardTemplateGallery
        open
        workspaceId="workspace-1"
        identityId="user-1"
        templates={[template]}
        onClose={vi.fn()}
        {...props}
      />
    </QueryClientProvider>,
  );
}

const dryRunResult = {
  dry_run: true,
  actions: [{ item: "board", name: "delivery", target: "delivery", action: "create", conflict: false }],
  created: 1,
  replaced: 0,
  renamed: 0,
  skipped: 0,
};

beforeEach(() => {
  importBoardConfig.mockReset();
  window.localStorage.clear();
});

describe("BoardTemplateGallery", () => {
  it("previews columns, views and presets through the import dry run", async () => {
    importBoardConfig.mockResolvedValue(dryRunResult);
    renderGallery();

    expect(await screen.findByText(/Backlog/)).toBeTruthy();
    expect(screen.getByText(/Done/)).toBeTruthy();
    expect(screen.getByText(/kanban, list/)).toBeTruthy();
    expect(screen.getByText(/Urgent/)).toBeTruthy();
    expect(screen.getByText(/priority: critical/)).toBeTruthy();
    await waitFor(() =>
      expect(importBoardConfig).toHaveBeenCalledWith({
        workspace_id: "workspace-1",
        conflict: "rename",
        dry_run: true,
        document: template.document,
      }),
    );
  });

  it("warns about a newer template version and disables import", async () => {
    importBoardConfig.mockResolvedValue({
      ...dryRunResult,
      actions: [],
      created: 0,
      version: {
        format: "kanbanos.board",
        format_version: 3,
        version: 3,
        current_version: 2,
        status: "newer",
        compatible: false,
        warnings: ["template format v3 is newer than the supported v2; upgrade KanbanOS before importing"],
      },
    });
    renderGallery();

    expect(await screen.findByText(/newer than the supported v2/)).toBeTruthy();
    expect((screen.getByRole("button", { name: "Use template" }) as HTMLButtonElement).disabled).toBe(true);
  });

  it("shows an empty state when there are no templates", () => {
    renderGallery({ templates: [] });
    expect(screen.getByText("No templates yet")).toBeTruthy();
    expect(importBoardConfig).not.toHaveBeenCalled();
  });

  it("shows a validation error with a retry action", async () => {
    importBoardConfig.mockRejectedValue(new Error("board.workflow_key is required"));
    const user = userEvent.setup();
    renderGallery();

    expect(await screen.findByText("Template could not be validated")).toBeTruthy();
    expect(screen.getByText("board.workflow_key is required")).toBeTruthy();
    await user.click(screen.getByRole("button", { name: "Try again" }));
    await waitFor(() => expect(importBoardConfig).toHaveBeenCalledTimes(2));
  });


  it("filters by search and shows the empty result state", async () => {
    importBoardConfig.mockResolvedValue(dryRunResult);
    const user = userEvent.setup();
    renderGallery();
    await screen.findByText(/Backlog/);

    await user.type(screen.getByRole("textbox", { name: "Search templates" }), "no such template");
    expect(await screen.findByText("No templates match")).toBeTruthy();
    expect(screen.getByText("Nothing to preview")).toBeTruthy();
  });

  it("moves the template selection with the keyboard", async () => {
    importBoardConfig.mockResolvedValue(dryRunResult);
    const second: BoardTemplate = {
      ...template,
      id: "template-2",
      name: "Bug board",
      category: "Quality",
      document: { ...template.document, board: { ...template.document.board, key: "bugs", name: "Bugs" } },
    };
    const user = userEvent.setup();
    renderGallery({ templates: [template, second] });
    await screen.findByText(/Backlog/);

    const first = screen.getByRole("button", { name: "Preview Delivery board" });
    first.focus();
    await user.keyboard("{ArrowDown}");
    const next = screen.getByRole("button", { name: "Preview Bug board" });
    expect(document.activeElement).toBe(next);
    expect(next.getAttribute("aria-pressed")).toBe("true");
  });

  it("keeps favorites per user in local storage", async () => {
    importBoardConfig.mockResolvedValue(dryRunResult);
    const user = userEvent.setup();
    renderGallery();
    await screen.findByText(/Backlog/);

    const favorite = screen.getByRole("button", { name: "Favorite Delivery board" });
    await user.click(favorite);
    expect(screen.getByRole("button", { name: "Unfavorite Delivery board" }).getAttribute("aria-pressed")).toBe("true");
    expect(window.localStorage.getItem("kanbanos_board_template_prefs:user-1")).toContain("template-1");
  });

  it("imports the previewed template with one click", async () => {
    importBoardConfig
      .mockResolvedValueOnce(dryRunResult)
      .mockResolvedValueOnce({ ...dryRunResult, dry_run: false, board_id: "board-new" });
    const onImported = vi.fn();
    const onClose = vi.fn();
    const user = userEvent.setup();
    renderGallery({ onImported, onClose });

    await screen.findByText(/Backlog/);
    await user.click(screen.getByRole("button", { name: "Use template" }));
    await waitFor(() => expect(onImported).toHaveBeenCalledWith(expect.objectContaining({ board_id: "board-new" })));
    expect(importBoardConfig).toHaveBeenLastCalledWith({
      workspace_id: "workspace-1",
      conflict: "rename",
      dry_run: false,
      document: template.document,
    });
    expect(onClose).toHaveBeenCalled();
  });
});
