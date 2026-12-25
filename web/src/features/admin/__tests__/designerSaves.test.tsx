import { fireEvent, render, screen, waitFor } from "@testing-library/react";
import type { ComponentType } from "react";
import { MemoryRouter } from "react-router-dom";
import { afterEach, expect, it, vi } from "vitest";
import BoardDesignerPage from "../BoardDesignerPage";
import EntityDesignerPage from "../EntityDesignerPage";
import HierarchyDesignerPage from "../HierarchyDesignerPage";
import WorkflowDesignerPage from "../WorkflowDesignerPage";

vi.mock("../tenantPermission", () => ({ useMayAdminister: () => true, NeedsPermission: () => null }));
vi.mock("@/features/board/useCanCreateBoard", () => ({ useCanCreateBoard: () => ({ canCreate: true }) }));

/** Serves the given data by path and records the bodies that are saved. */
function serve(data: Record<string, unknown>) {
  const saved: Record<string, unknown>[] = [];
  vi.stubGlobal(
    "fetch",
    vi.fn(async (url: string, init?: RequestInit) => {
      const path = url.replace("/api/v1", "").split("?")[0]!;
      if ((init?.method ?? "GET") !== "GET") saved.push(JSON.parse(String(init?.body)));
      return new Response(JSON.stringify({ data: data[path] ?? [] }));
    }),
  );
  return saved;
}
afterEach(() => vi.unstubAllGlobals());

async function save(Page: ComponentType, button: string, edit?: () => void) {
  const { unmount } = render(<MemoryRouter><Page /></MemoryRouter>);
  await waitFor(() => expect((screen.getByRole("button", { name: button }) as HTMLButtonElement).disabled).toBe(false), {
    timeout: 10_000,
  });
  edit?.();
  fireEvent.click(screen.getByRole("button", { name: button }));
  await waitFor(() => expect(screen.getByText(/saved/i)).toBeTruthy());
  unmount();
}
const type = (label: string, value: string) => {
  fireEvent.change(screen.getAllByLabelText(label)[0]!, { target: { value } });
};

const workflow = (key: string, states: string[]) => ({ id: key, key, document: { states: states.map((k) => ({ key: k, label: k })) } });
const column = {
  key: "todo", label: "To do", state_keys: ["todo"], position: 0, wip_limit: 3, color: "#123456",
  description: "Not started", collapsed_by_default: true,
};
const board = {
  id: "b1", tenant_id: "t1", workspace_id: "w1", key: "dev", name: "Dev", version: 3, icon: "rocket", color: "#123456",
  workflow_key: "simple", task_types: ["task"], columns: [column], card_fields: ["tags"],
  swimlanes: { mode: "custom_field", field_key: "team" }, wip: { board_level: 12, behavior: "block", notify: true },
  default_view: "kanban", allowed_views: ["kanban", "list"],
};
const boardData = {
  "/workspaces": [{ id: "w1", name: "Main" }],
  "/workflows": [workflow("simple", ["todo"]), workflow("review", ["todo", "review"])],
  "/boards": [board],
  "/boards/b1/snapshot": { definition: board },
};

it("sends only what was edited on a board", async () => {
  const saved = serve(boardData);
  await save(BoardDesignerPage, "Save board");
  expect(saved.pop()).toEqual({ expected_version: 3 });

  await save(BoardDesignerPage, "Save board", () => type("Label", "Next"));
  expect(saved.pop()).toEqual({ columns: [{ ...column, label: "Next" }], expected_version: 3 });

  await save(BoardDesignerPage, "Save board", () => {
    type("Default view", "list");
    type("Swimlanes mode", "assignee");
  });
  expect(saved.pop()).toEqual({ default_view: "list", swimlanes: { mode: "assignee" }, expected_version: 3 });
}, 20_000);

it("offers the views a board allows, and drops states that another workflow does not have", async () => {
  const old = { ...column, key: "old", label: "Old", state_keys: ["todo", "gone"] };
  const data = { ...board, columns: [old] };
  const saved = serve({ ...boardData, "/boards/b1/snapshot": { definition: data } });
  await save(BoardDesignerPage, "Save board", () => {
    const views = [...(screen.getByLabelText("Default view") as HTMLSelectElement).options].map((o) => o.value);
    expect(views).toEqual(["kanban", "list"]);
    type("Workflow", "review");
  });
  expect(saved.pop()).toEqual({
    workflow_key: "review", columns: [{ ...old, state_keys: ["todo"] }], expected_version: 3,
  });
}, 20_000);

it("keeps the entity type settings that the page does not show", async () => {
  const entityType = {
    id: "e1", tenant_id: "t1", key: "invoice", name: "Invoice", icon: "file", color: "#123456", is_hierarchy_bound: true,
    bound_node_types: ["team"], default_permissions: ["view"], lifecycle_statuses: ["open", "paid"], display_config: { title: "no" },
    attributes: [
      { key: "total", label: "Total", type: "formula", required: false, searchable: false, filterable: true, sortable: true,
        expression: "net * 1.2", sensitivity: "internal", read_only: true },
      { key: "size", label: "Size", type: "single_select", required: true, searchable: false, filterable: false,
        options: [{ value: "s", label: "Small", color: "#111111" }, { value: "m", label: "Medium" }] },
    ],
  };
  const saved = serve({ "/entity-types": [entityType], "/workspaces": [] });
  await save(EntityDesignerPage, "Save (upsert)");
  expect(saved.pop()).toMatchObject(entityType);

  await save(EntityDesignerPage, "Save (upsert)", () => {
    fireEvent.change(screen.getByPlaceholderText("optionA, optionB"), { target: { value: "s, m, l" } });
  });
  expect((saved.pop()!.attributes as { options: unknown }[])[1]!.options).toEqual([
    ...entityType.attributes[1]!.options!, { value: "l", label: "l" },
  ]);
}, 20_000);

it.each([
  ["workflow", WorkflowDesignerPage, "Label", {
    name: "Flow", description: "", initial_state: "todo", extra: { kept: true },
    states: [{ key: "todo", label: "To do", category: "open", is_initial: true, is_terminal: false, sort_order: 0, description: "First" },
      { key: "done", label: "Done", category: "done", is_initial: false, is_terminal: true, sort_order: 1 }],
    transitions: [{ key: "finish", from: "todo", to: "done", label: "Finish", required_fields: ["resolution"],
      guards: [{ type: "approval_count_met", config: { count: 2 } }] }],
  }],
  ["hierarchy", HierarchyDesignerPage, null, {
    name: "Org", description: "", extra: { kept: true },
    node_types: [{ key: "team", label: "Team", is_container: true, is_board: false, max_depth: 3, metadata_schema: { type: "object" } }],
    relationships: [{ parent: "org", child: "team", max_children: 5 }],
  }],
])("keeps the %s settings that the page does not show", async (_name, Page, transitionLabel, document) => {
  const saved = serve({
    "/configurations": [{ id: "c1", key: "main", name: "Main", status: "draft" }],
    "/configurations/c1/versions": [{ id: "v1", version: 1, status: "draft", document }],
  });
  await save(Page, "Save draft");
  expect(saved.pop()).toMatchObject({ document });
  if (!transitionLabel) return;
  // Renaming a transition keeps the key that agents and rules use.
  await save(Page, "Save draft", () => {
    fireEvent.change(screen.getByDisplayValue("Finish"), { target: { value: "Close" } });
  });
  expect((saved.pop()!.document as { transitions: unknown[] }).transitions[0]).toMatchObject({ key: "finish", label: "Close" });
}, 20_000);
