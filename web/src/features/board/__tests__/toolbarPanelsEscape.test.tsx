import { useState } from "react";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { fireEvent, render, screen } from "@testing-library/react";
import { describe, expect, it, vi } from "vitest";
import { BoardToolbar } from "../BoardToolbar";
import { ColumnPreferencesMenu } from "../ColumnPreferencesMenu";
import { SavedViewsMenu } from "../SavedViewsMenu";
import { emptyFilters } from "../boardFilters";
import type { ColumnPreferencesController } from "../useColumnPreferences";
import type { SavedViewsController } from "../useBoardSavedViews";

const columnsController = (): ColumnPreferencesController => ({
  preferences: { version: 1, order: ["todo"], hidden: [] },
  toggle: vi.fn(),
  move: vi.fn(),
  reset: vi.fn(),
});

const viewsController = (): SavedViewsController => ({
  views: [],
  source: "local",
  isLoading: false,
  isError: false,
  error: null,
  refetch: vi.fn(),
  saving: false,
  renaming: false,
  removing: false,
  updating: false,
  busy: false,
  save: vi.fn(),
  rename: vi.fn(),
  remove: vi.fn(),
  setSharing: vi.fn(),
});

describe("board toolbar popovers close on Escape from anywhere", () => {
  it("closes the columns panel and returns focus to its trigger", () => {
    render(
      <ColumnPreferencesMenu
        columns={[{ key: "todo", label: "To do" }]}
        controller={columnsController()}
      />,
    );
    const trigger = screen.getByRole("button", { name: /Columns/ });
    fireEvent.click(trigger);
    expect(document.getElementById("column-preferences-panel")).toBeTruthy();

    // Focus is not inside the panel; Escape must still close it.
    fireEvent.keyDown(document.body, { key: "Escape" });
    expect(document.getElementById("column-preferences-panel")).toBeNull();
    expect(document.activeElement).toBe(trigger);
  });

  it("closes the saved views panel and returns focus to its trigger", () => {
    render(
      <SavedViewsMenu
        controller={viewsController()}
        filters={emptyFilters()}
        activeViewId={null}
        defaultViewId={null}
        onApply={vi.fn()}
        onSetDefault={vi.fn()}
        onSave={vi.fn(async () => true)}
        onRename={vi.fn(async () => true)}
        onDelete={vi.fn(async () => true)}
        onSetSharing={vi.fn(async () => true)}
        onCopyLink={vi.fn(async () => true)}
      />,
    );
    const trigger = screen.getByRole("button", { name: /Views/ });
    fireEvent.click(trigger);
    expect(document.getElementById("saved-views-panel")).toBeTruthy();

    fireEvent.keyDown(document.body, { key: "Escape" });
    expect(document.getElementById("saved-views-panel")).toBeNull();
    expect(document.activeElement).toBe(trigger);
  });

  it("closes the filter panel on Escape and returns focus to its trigger", () => {
    function Harness() {
      const [open, setOpen] = useState(true);
      return (
        <BoardToolbar
          title="Board"
          createLabel="New task"
          onCreateTask={vi.fn()}
          filters={emptyFilters()}
          onChangeFilters={vi.fn()}
          typeOptions={[]}
          priorityOptions={[]}
          assigneeOptions={[]}
          tagOptions={[]}
          componentOptions={[]}
          fixVersionOptions={[]}
          milestoneOptions={[]}
          panelOpen={open}
          onTogglePanel={() => setOpen((value) => !value)}
          viewsMenu={null}
          views={["kanban"]}
          activeView="kanban"
          onChangeView={vi.fn()}
          swimlaneBy="none"
          onChangeSwimlane={vi.fn()}
          agingWarnHours={24}
          onAgingWarnHoursChange={vi.fn()}
          wipWarnRatio={0.8}
          onWipWarnRatioChange={vi.fn()}
        />
      );
    }
    render(
      <QueryClientProvider client={new QueryClient()}>
        <Harness />
      </QueryClientProvider>,
    );
    const trigger = screen.getByRole("button", { name: /Filters/ });
    expect(trigger.getAttribute("aria-keyshortcuts")).toBe("f");
    expect(trigger.getAttribute("title")).toBe("Filters (f)");
    expect(document.getElementById("board-filter-panel")).toBeTruthy();

    fireEvent.keyDown(document.body, { key: "Escape" });

    expect(document.getElementById("board-filter-panel")).toBeNull();
    expect(document.activeElement).toBe(trigger);
  });

  it("closes the filter panel on an outside click but stays open on an inside click", () => {
    function Harness() {
      const [open, setOpen] = useState(true);
      return (
        <BoardToolbar
          title="Board"
          createLabel="New task"
          onCreateTask={vi.fn()}
          filters={emptyFilters()}
          onChangeFilters={vi.fn()}
          typeOptions={[]}
          priorityOptions={[]}
          assigneeOptions={[]}
          tagOptions={[]}
          componentOptions={[]}
          fixVersionOptions={[]}
          milestoneOptions={[]}
          panelOpen={open}
          onTogglePanel={() => setOpen((value) => !value)}
          viewsMenu={null}
          views={["kanban"]}
          activeView="kanban"
          onChangeView={vi.fn()}
          swimlaneBy="none"
          onChangeSwimlane={vi.fn()}
          agingWarnHours={24}
          onAgingWarnHoursChange={vi.fn()}
          wipWarnRatio={0.8}
          onWipWarnRatioChange={vi.fn()}
        />
      );
    }
    render(
      <QueryClientProvider client={new QueryClient()}>
        <Harness />
      </QueryClientProvider>,
    );
    const trigger = screen.getByRole("button", { name: /Filters/ });
    const panel = document.getElementById("board-filter-panel") as HTMLElement;
    expect(panel).toBeTruthy();

    fireEvent.mouseDown(panel);
    expect(document.getElementById("board-filter-panel")).toBeTruthy();

    fireEvent.mouseDown(document.body);
    expect(document.getElementById("board-filter-panel")).toBeNull();
    expect(document.activeElement).toBe(trigger);
  });
});
