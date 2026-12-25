import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { beforeEach, describe, expect, it, vi } from "vitest";
import { CreateTaskDialog } from "../CreateTaskDialog";

vi.mock("@/lib/api", async (importOriginal) => {
  const actual = await importOriginal<typeof import("@/lib/api")>();
  const page = <T,>(items: T[]) => Object.assign(items, { total: items.length, items, limit: 50, offset: 0 });
  const severity = {
    key: "severity",
    label: "Severity",
    type: "single_select",
    required: true,
    options: [{ value: "major", label: "Major" }],
  };
  return {
    ...actual,
    createTask: vi.fn(async () => ({ id: "t1", number: 5 })),
    listTaskTypes: vi.fn(async () =>
      page([
        { key: "task", name: "Task", attribute_schema: [] },
        { key: "bug", name: "Bug", attribute_schema: [severity, { key: "pr_url", label: "PR", type: "url" }] },
      ]),
    ),
    listCardTemplates: vi.fn(async () => []),
    listBoards: vi.fn(async () => page([])),
    searchHierarchy: vi.fn(async () => page([])),
  };
});

import { createTask } from "@/lib/api";

const onClose = vi.fn();

async function openAsBug() {
  render(
    <QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}>
      <CreateTaskDialog open onClose={onClose} workspaceId="w1" />
    </QueryClientProvider>,
  );
  await screen.findByRole("option", { name: "Bug" });
  await userEvent.selectOptions(screen.getByLabelText("Type"), "bug");
  await userEvent.type(screen.getByLabelText("Title"), "Login fails");
}

const submit = () => userEvent.click(screen.getByRole("button", { name: "Create task" }));

describe("CreateTaskDialog, a type with a required attribute", () => {
  beforeEach(() => vi.clearAllMocks());

  it("asks for it in a normal field and sends it", async () => {
    await openAsBug();
    await userEvent.selectOptions(screen.getByLabelText(/Severity/), "Major");
    await submit();
    await waitFor(() => expect(onClose).toHaveBeenCalled());
    expect(vi.mocked(createTask).mock.calls[0][0]).toMatchObject({
      type_key: "bug",
      attributes: { severity: "major" },
    });
  });

  it("names the missing one and goes to it, without asking the server", async () => {
    await openAsBug();
    await submit();
    expect(screen.getByRole("alert").textContent).toBe("Severity is required");
    expect(document.activeElement).toBe(screen.getByLabelText(/Severity/));
    expect(createTask).not.toHaveBeenCalled();
  });

  it("still accepts the value written as JSON", async () => {
    await openAsBug();
    const json = screen.getByLabelText("Attributes (JSON)");
    await userEvent.clear(json);
    await userEvent.click(json);
    await userEvent.paste('{"severity":"major","pr_url":"https://example.com/1"}');
    await submit();
    await waitFor(() => expect(createTask).toHaveBeenCalled());
    expect(vi.mocked(createTask).mock.calls[0][0].attributes).toEqual({
      severity: "major",
      pr_url: "https://example.com/1",
    });
  });

  it("does not ask for anything extra for a type without required attributes", async () => {
    await openAsBug();
    await userEvent.selectOptions(screen.getByLabelText("Type"), "task");
    expect(screen.queryByLabelText(/Severity/)).toBeNull();
    await submit();
    await waitFor(() => expect(createTask).toHaveBeenCalled());
    expect(vi.mocked(createTask).mock.calls[0][0].attributes).toEqual({});
  });
});
