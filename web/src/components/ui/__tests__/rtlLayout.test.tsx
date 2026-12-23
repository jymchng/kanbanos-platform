import { fireEvent, render, screen } from "@testing-library/react";
import { describe, expect, it, vi } from "vitest";
import { Drawer } from "../Drawer";
import { SavedViewsMenu } from "@/features/board/SavedViewsMenu";
import { emptyFilters } from "@/features/board/boardFilters";
import type { SavedViewsController } from "@/features/board/useBoardSavedViews";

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

describe("RTL-safe layout primitives", () => {
  it("puts the drawer on the inline-end side in both directions", () => {
    render(
      <Drawer open onClose={() => {}} title="Details">
        <p>Body</p>
      </Drawer>,
    );
    const panel = screen.getByRole("dialog");
    // ms-auto / border-s mirror automatically under dir=rtl; ml-auto / border-l do not.
    expect(panel.className).toContain("ms-auto");
    expect(panel.className).toContain("border-s");
  });

  it("anchors the saved views dropdown to the inline-end edge", () => {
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
    expect(panel?.className).toContain("sm:end-0");
  });
});
