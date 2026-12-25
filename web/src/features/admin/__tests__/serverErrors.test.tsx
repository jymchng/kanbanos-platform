import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { fireEvent, render, screen, within } from "@testing-library/react";
import { MemoryRouter } from "react-router-dom";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import AgentsAdminPage from "../AgentsAdminPage";
import BoardDesignerPage from "../BoardDesignerPage";
import EntityDesignerPage from "../EntityDesignerPage";
import HierarchyDesignerPage from "../HierarchyDesignerPage";
import WorkflowDesignerPage from "../WorkflowDesignerPage";

// The real client runs against these answers; every write is refused.
let refusal: { message: string; field?: string };

const board = {
  id: "b1", key: "main", name: "Main board", workspace_id: "w1", workflow_key: "flow", task_types: [], default_view: "kanban",
  columns: [{ key: "todo", label: "To do", state_keys: ["todo"], position: 0 }], swimlanes: { mode: "none" }, wip: { behavior: "warn" },
};

function answer(url: string): unknown {
  if (url.includes("/workspaces")) return [{ id: "w1", name: "Main" }];
  if (url.includes("/snapshot")) return { definition: board, columns: [] };
  if (url.includes("/boards")) return [board];
  if (url.includes("/workflows")) return [{ key: "flow", name: "Flow", document: { states: [{ key: "todo", label: "To do" }], transitions: [] } }];
  if (url.includes("/entity-types")) return [{ id: "e1", key: "risk", name: "Risk", attributes: [{ key: "owner", label: "Owner", type: "text" }] }];
  return [];
}

beforeEach(() => {
  vi.stubGlobal("fetch", vi.fn(async (url: string, init?: RequestInit) => {
    const write = !["GET", undefined].includes(init?.method);
    const body = write
      ? { data: { error: { code: "conflict", message: refusal.message, details: refusal.field ? { field: refusal.field } : null } } }
      : { data: answer(String(url)) };
    return new Response(JSON.stringify(body), { status: write ? 409 : 200, headers: { "Content-Type": "application/json" } });
  }));
});
afterEach(() => {
  vi.unstubAllGlobals();
});

const open = (Page: React.ComponentType) =>
  render(
    <QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}>
      <MemoryRouter><Page /></MemoryRouter>
    </QueryClientProvider>,
  );

const type = (label: string | RegExp, value: string) =>
  fireEvent.change(within(screen.getByRole("dialog")).getByLabelText(label), { target: { value } });

async function expectPointedAt(input: () => HTMLElement, reason: string) {
  const alert = await screen.findByRole("alert");
  expect(alert.textContent).toBe(reason);
  expect(input().getAttribute("aria-invalid")).toBe("true");
  expect(input().getAttribute("aria-describedby")).toBe(alert.id);
  expect(document.activeElement).toBe(input());
}

describe("a refused save shows the server's reason at the field it names", () => {
  it.each([
    ["workflow", WorkflowDesignerPage, "New workflow", "Create", "Key (stable identifier)", "Name", "key"],
    ["hierarchy schema", HierarchyDesignerPage, "New schema", "Create", "Key (stable identifier)", "Name", "key"],
    ["entity type", EntityDesignerPage, "New entity type", "Create", "Key (stable identifier)", "Name", "key"],
    ["agent", AgentsAdminPage, "Register agent", "Register", "Username", "Display name", "username"],
  ])("%s", async (_name, Page, opener, submit, first, second, field) => {
    refusal = { message: `that ${field} already exists`, field };
    open(Page);
    fireEvent.click(await screen.findByRole("button", { name: opener }));
    type(first, "taken");
    type(second, "Taken");
    fireEvent.click(within(screen.getByRole("dialog")).getByRole("button", { name: submit }));
    await expectPointedAt(() => within(screen.getByRole("dialog")).getByLabelText(first), refusal.message);
  });

  it("board", async () => {
    refusal = { message: "columns[0].key must be a lowercase snake_case key", field: "columns[0].key" };
    open(BoardDesignerPage);
    const save = await screen.findByRole("button", { name: "Save board" });
    fireEvent.click(save);
    await expectPointedAt(() => screen.getByDisplayValue("todo"), refusal.message);
  });

  it("attribute of an entity type", async () => {
    refusal = { message: "attributes[0].key must be a lowercase snake_case key", field: "attributes[0].key" };
    open(EntityDesignerPage);
    fireEvent.click(await screen.findByRole("button", { name: "Save (upsert)" }));
    await expectPointedAt(() => screen.getByDisplayValue("owner"), refusal.message);
  });
});

it("shows a reason about no field without pointing anywhere", async () => {
  refusal = { message: "forbidden: configure is not allowed" };
  open(WorkflowDesignerPage);
  fireEvent.click(await screen.findByRole("button", { name: "New workflow" }));
  type("Key (stable identifier)", "flow");
  type("Name", "Flow");
  fireEvent.click(within(screen.getByRole("dialog")).getByRole("button", { name: "Create" }));
  expect((await screen.findByRole("alert")).textContent).toBe(refusal.message);
  expect(document.querySelector("[aria-invalid]")).toBeNull();
});
