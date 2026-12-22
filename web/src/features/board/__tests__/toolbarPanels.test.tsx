import { fireEvent, render } from "@testing-library/react";
import { describe, expect, it, vi } from "vitest";
import { ColumnPreferencesMenu } from "../ColumnPreferencesMenu";
import { SavedViewsMenu } from "../SavedViewsMenu";
import { emptyFilters } from "../boardFilters";
import type { ColumnPreferencesController } from "../useColumnPreferences";
import type { SavedViewsController } from "../useBoardSavedViews";

/**
 * Both toolbar popovers used to be absolutely positioned against their
 * trigger. In the narrow board toolbar the trigger sits mid-row, so at 360 and
 * 480 px the Columns panel ran off the left edge and the Views panel off the
 * right. They are viewport-anchored sheets below `sm` now; these assertions
 * guard that contract (jsdom cannot measure layout).
 */
describe("board toolbar panels stay inside the viewport on narrow screens", () => {
  it("anchors the column preferences panel to the viewport below sm", () => {
    const controller: ColumnPreferencesController = {
      preferences: { version: 1, order: ["todo", "doing"], hidden: [] },
      toggle: vi.fn(),
      move: vi.fn(),
      reset: vi.fn(),
    };
    render(
      <ColumnPreferencesMenu
        columns={[
          { key: "todo", label: "To do" },
          { key: "doing", label: "Doing" },
        ]}
        controller={controller}
      />,
    );

    fireEvent.click(document.querySelector('button[aria-controls="column-preferences-panel"]') as HTMLElement);
    const panel = document.getElementById("column-preferences-panel");
    expect(panel).toBeTruthy();
    for (const cls of ["fixed", "inset-x-3", "bottom-3", "overflow-y-auto", "sm:absolute", "sm:right-0", "sm:w-72"]) {
      expect(panel?.className).toContain(cls);
    }
  });

  it("anchors the saved views panel to the viewport below sm", () => {
    const controller: SavedViewsController = {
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
    };
    render(
      <SavedViewsMenu
        controller={controller}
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

    fireEvent.click(document.querySelector('button[aria-controls="saved-views-panel"]') as HTMLElement);
    const panel = document.getElementById("saved-views-panel");
    expect(panel).toBeTruthy();
    for (const cls of ["fixed", "inset-x-3", "bottom-3", "overflow-y-auto", "sm:absolute", "sm:right-0", "sm:w-80"]) {
      expect(panel?.className).toContain(cls);
    }
  });
});
