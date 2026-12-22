import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { fireEvent, render, screen, waitFor } from "@testing-library/react";
import { beforeEach, describe, expect, it, vi } from "vitest";
import { importBoardConfig } from "@/lib/api";
import { BoardTemplateGallery } from "../BoardTemplateGallery";
import { BUILT_IN_BOARD_TEMPLATES } from "../templates";
import {
  readTemplateDiffHistory,
  templateDiffHistoryKey,
  writeTemplateDiffHistory,
} from "../templateDiffHistory";

vi.mock("@/lib/api", async (importOriginal) => {
  const actual = await importOriginal<typeof import("@/lib/api")>();
  return { ...actual, importBoardConfig: vi.fn() };
});

const templates = BUILT_IN_BOARD_TEMPLATES.slice(0, 2);
const [first, second] = templates;
const importMock = vi.mocked(importBoardConfig);

function renderGallery() {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  return render(
    <QueryClientProvider client={client}>
      <BoardTemplateGallery open workspaceId="ws-1" identityId="user-1" templates={templates} onClose={() => {}} />
    </QueryClientProvider>,
  );
}

beforeEach(() => {
  window.localStorage.clear();
  importMock.mockReset();
  importMock.mockResolvedValue({} as never);
});

describe("BoardTemplateGallery diff history", () => {
  it("records a template only when the user selects it", async () => {
    renderGallery();

    // Opening the gallery auto-selects the first template but must not record it.
    await screen.findAllByText(first.name);
    expect(readTemplateDiffHistory(window.localStorage, "user-1").entries).toEqual([]);

    fireEvent.click(screen.getByText(second.name).closest("button")!);

    await waitFor(() => {
      const entries = readTemplateDiffHistory(window.localStorage, "user-1").entries;
      expect(entries.map((entry) => entry.templateId)).toEqual([second.id]);
    });
  });

  it("clears active filters when reopening a history entry", async () => {
    writeTemplateDiffHistory(window.localStorage, "user-1", [
      {
        templateId: first.id,
        templateName: first.name,
        version: 1,
        timestamp: "2026-01-01T00:00:00Z",
        pinned: false,
      },
    ]);
    expect(window.localStorage.getItem(templateDiffHistoryKey("user-1"))).toBeTruthy();
    renderGallery();

    const search = screen.getByLabelText("Search templates");
    // Hide the first template so reopening it would select the wrong one
    // unless the filters are cleared.
    fireEvent.change(search, { target: { value: second.name } });

    fireEvent.click(screen.getByText(first.name).closest("button")!);

    await waitFor(() => expect((search as HTMLInputElement).value).toBe(""));
    const details = screen.getByText("Side-by-side JSON diff").closest("details");
    await waitFor(() => expect(details?.open).toBe(true));
  });
});
