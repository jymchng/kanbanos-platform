import { cleanup, fireEvent, render, screen, waitFor } from "@testing-library/react";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { MemoryRouter } from "react-router-dom";
import { beforeEach, describe, expect, it, vi } from "vitest";
import type { AutomationDef, BoardDefinition, WorkflowDefinition } from "@/lib/api";
import { boardsOf, copyDraft, copyName, misfits, NONE } from "../copyRule";
import AutomationsPage from "../AutomationsPage";

const mocks = vi.hoisted(() => ({
  post: vi.fn(),
  getAutomation: vi.fn(),
  getAutomationCatalog: vi.fn(),
  getIdentity: vi.fn(),
  getMe: vi.fn(),
  listAutomations: vi.fn(),
  listAutomationRuns: vi.fn(),
  listBoards: vi.fn(),
  listCardTemplates: vi.fn(),
  listTags: vi.fn(),
  listIdentitiesByIds: vi.fn(),
  listTaskTypes: vi.fn(),
  listWorkflows: vi.fn(),
  searchIdentities: vi.fn(),
}));

vi.mock("@/lib/api", async (importOriginal) => {
  const actual = await importOriginal<typeof import("@/lib/api")>();
  return { ...actual, ...mocks, api: { ...actual.api, post: mocks.post } };
});

const RITA = "a1000000-0000-4000-8000-000000000009";
const board = (id: string, name: string, more: Partial<BoardDefinition> = {}) => ({
  id, name, tenant_id: "t1", workspace_id: "w1", key: id, workflow_key: "dev", task_types: ["bug"],
  columns: [{ key: "doing", label: "Doing", state_keys: ["doing"], wip_limit: 2 }], ...more,
}) as unknown as BoardDefinition;
const boards = [
  board("b1", "Team"),
  board("b2", "Lab", {
    workspace_id: "w2", workflow_key: "lab", task_types: ["trial"],
    columns: [{ key: "running", label: "Running", state_keys: ["running"], wip_limit: 1 }],
  }),
  board("b3", "Ideas", { columns: [{ key: "all", label: "All", state_keys: ["doing"], wip_limit: null }] }),
];
const workflows = [
  { key: "dev", document: { states: [{ key: "doing", label: "Doing" }], transitions: [{ key: "go", label: "Go" }] } },
  { key: "lab", document: { states: [{ key: "running", label: "Running" }], transitions: [{ key: "run", label: "Run" }] } },
] as unknown as WorkflowDefinition[];
const rule = {
  id: "a1", tenant_id: "t1", workspace_id: "w1", key: "old", name: "Old cards", description: "", enabled: true,
  trigger: { type: "task_stale", config: { threshold: "72h", board_id: "b1", state_keys: ["doing"] } },
  conditions: [], actions: [{ type: "change_status", config: { transition_key: "go" } }],
  execution_policy: { stop_on_action_error: true, max_runs_per_hour: 5 }, version: 3, problems: [],
} as unknown as AutomationDef;

beforeEach(() => {
  cleanup();
  vi.resetAllMocks();
  mocks.getMe.mockResolvedValue({ identity: {}, memberships: [{ resource_type: "tenant", role_keys: ["tenant_owner"] }] });
  mocks.listAutomations.mockResolvedValue([rule]);
  mocks.listAutomationRuns.mockResolvedValue([]);
  mocks.getAutomationCatalog.mockResolvedValue({
    triggers: ["task_stale", "due_date_exceeded", "wip_limit_exceeded", "workflow_transition"].map((type) => ({ type, about_card: true })),
    actions: ["send_notification", "change_status", "assign_user"].map((type) => ({ type, about_card: false, required: [] })),
    conditions: ["field"], operators: ["equals", "not_equals"],
  });
  mocks.listBoards.mockResolvedValue(boards);
  mocks.listWorkflows.mockResolvedValue(workflows);
  mocks.listTaskTypes.mockResolvedValue([]);
  mocks.listCardTemplates.mockResolvedValue([]);
  mocks.listTags.mockResolvedValue([{ id: "g1", tenant_id: "t1", key: "check", name: "Please check" }]);
  const rita = { id: RITA, display_name: "Rita", username: "rita" };
  mocks.searchIdentities.mockResolvedValue({ items: [rita], hasMore: false });
  mocks.listIdentitiesByIds.mockResolvedValue([rita]);
  mocks.post.mockResolvedValue({ data: { id: "a1" } });
});

async function open(button: string) {
  render(
    <QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}>
      <MemoryRouter><AutomationsPage /></MemoryRouter>
    </QueryClientProvider>,
  );
  const found = await screen.findByRole("button", { name: button });
  await waitFor(() => expect(found).toHaveProperty("disabled", false));
  fireEvent.click(found);
  return screen.findByRole("dialog");
}
const click = (name: string | RegExp) => fireEvent.click(screen.getByRole("button", { name }));
const choose = (label: string, value: string) => fireEvent.change(screen.getByLabelText(label), { target: { value } });
const sent = () => mocks.post.mock.calls.filter(([path]) => path === "/automations").map(([, body]) => body);

describe("a ready-made rule", () => {
  it("asks only for what is missing, says what will happen, and saves then", async () => {
    await open("New rule");
    click("Tell somebody when a card is overdue");
    const who = await screen.findByLabelText("Who?");
    click("Create rule");
    expect(screen.getByRole("alert").textContent).toContain("Still missing: person.");
    expect(document.activeElement).toBe(who);
    expect(sent()).toHaveLength(0);

    fireEvent.focus(who);
    fireEvent.change(who, { target: { value: "Rita" } });
    fireEvent.click(await screen.findByRole("option", { name: /Rita/ }));
    choose("Which board?", "b1");
    await screen.findByText("When a card on “Team” passes its due date, Rita gets a notification.");
    click("Create rule");
    await screen.findByText(/created and enabled/);
    await waitFor(() => expect(document.activeElement).toBe(screen.getByRole("button", { name: "New rule" })));
    expect(sent()).toEqual([expect.objectContaining({
      key: "rule_overdue", enabled: true, trigger: { type: "due_date_exceeded" },
      conditions: [{ type: "field", field: "board_id", op: "equals", value: "b1" }],
      actions: [{ type: "send_notification", config: { identity_id: RITA } }],
    })]);
  });

  it("fills the ordinary form without saving", async () => {
    await open("New rule");
    click("Hand a card back to its reporter");
    const which = await screen.findByLabelText("Which state?");
    expect(document.activeElement).toBe(which);
    choose("Which state?", "doing");
    click("Open in the full form");
    expect(await screen.findByDisplayValue("Hand a card back to its reporter")).toBeTruthy();
    expect(screen.getByDisplayValue(/moves to “Doing”, its reporter is added/)).toBeTruthy();
    expect(sent()).toHaveLength(0);
    await waitFor(() => expect(screen.getByRole("button", { name: "Create" })).toHaveProperty("disabled", false));
    click("Create");
    await waitFor(() => expect(sent()).toEqual([expect.objectContaining({
      key: "rule_to_reporter", enabled: true,
      conditions: [{ type: "field", field: "to_state", op: "equals", value: "doing" }],
      actions: [{ type: "assign_user", config: { identity_id: "reporter" } }],
    })]));
  });

  it("says when the board has no WIP limit, and where to set one", async () => {
    await open("New rule");
    click("Warn when a column is over its limit");
    fireEvent.change(await screen.findByLabelText("Which board?"), { target: { value: "b3" } });
    expect(screen.getByRole("link", { name: "Set a limit in the board designer" }).getAttribute("href")).toBe("/workspaces/w1/board-designer");
    expect(screen.getByRole("button", { name: "Create rule" })).toHaveProperty("disabled", true);
    choose("Which board?", "b1");
    expect(screen.getByRole("button", { name: "Create rule" })).toHaveProperty("disabled", false);
  });

  it("asks for a tag that exists, and says when there is none", async () => {
    await open("New rule");
    click("Tag cards that enter a state");
    await screen.findByLabelText("Which state?");
    choose("Which state?", "doing");
    click("Create rule");
    expect(screen.getByRole("alert").textContent).toContain("Still missing: tag.");
    choose("Which tag?", "check");
    await screen.findByText("When a card on any board moves to “Doing”, it gets the tag “Please check”.");
    click("Create rule");
    await waitFor(() => expect(sent()).toEqual([expect.objectContaining({ actions: [{ type: "add_tag", config: { tag_key: "check" } }] })]));

    cleanup();
    mocks.listTags.mockResolvedValue([]);
    await open("New rule");
    click("Tag cards that enter a state");
    expect((await screen.findByText(/There is no tag yet/)).getAttribute("role")).toBe("status");
  });

  it("offers to load the choices again, and an empty form", async () => {
    mocks.listWorkflows.mockRejectedValueOnce(new Error("offline"));
    await open("New rule");
    click("Hand a card back to its reporter");
    expect((await screen.findByRole("alert")).textContent).toContain("offline");
    click("Try again");
    await screen.findByLabelText("Which state?");
    click("Back");
    click("Start from scratch");
    expect(await screen.findByRole("button", { name: "Create" })).toBeTruthy();
  });
});

describe("a copy", () => {
  it("is switched off, and asks again for what the other board lacks", async () => {
    await open("Copy");
    fireEvent.change(await screen.findByLabelText("Board"), { target: { value: "b2" } });
    click("Create copy");
    expect(screen.getByRole("alert").textContent).toContain("state instead of “doing”, move instead of “go”");
    expect(sent()).toHaveLength(0);
    choose("State instead of “doing”", "running");
    choose("Move instead of “go”", "run");
    click("Create copy");
    await screen.findByText(/It is switched off/);
    expect(sent()).toEqual([{
      key: "old_copy", name: "Copy of Old cards", description: "", enabled: false, workspace_id: "w2",
      trigger: { type: "task_stale", config: { threshold: "72h", board_id: "b2", state_keys: ["running"] } },
      conditions: [], actions: [{ type: "change_status", config: { transition_key: "run" } }],
      execution_policy: { stop_on_action_error: true, max_runs_per_hour: 5 },
    }]);
  });

  it("stays switched off when it goes through the ordinary form", async () => {
    await open("Copy");
    await screen.findByLabelText("Board");
    click("Open in the full form");
    const create = await screen.findByRole("button", { name: "Create" });
    await waitFor(() => expect(create).toHaveProperty("disabled", false));
    fireEvent.click(create);
    await waitFor(() => expect(sent()).toEqual([expect.objectContaining({
      key: "old_copy", enabled: false, workspace_id: "w1", trigger: rule.trigger, actions: rule.actions,
      execution_policy: expect.objectContaining({ stop_on_action_error: true, max_runs_per_hour: 5 }),
    })]));
  });

  it("finds boards, columns, types and templates wherever a rule names them", () => {
    const def = {
      ...rule, name: "ü".repeat(70),
      trigger: { type: "wip_limit_exceeded", config: { board_id: "b1", column_key: "doing" } },
      conditions: [{ type: "or", children: [{ type: "state_in", value: ["doing"] }, { type: "tag_present", value: "doing" }] }],
      actions: [{ type: "create_task", config: { title: "x", board_id: "b1", type_key: "bug", template_id: "t9" } }],
      execution_policy: { alert_routing: [{ board_id: "b3", channels: ["email"] }] },
    } as unknown as AutomationDef;
    expect(boardsOf(def)).toEqual(["b1", "b3"]);
    expect(new TextEncoder().encode(copyName(def)).length).toBeLessThanOrEqual(120);
    const target = { b1: "b2", b3: "b3" };
    const found = misfits(def, target, { boards, workflows, templates: [] });
    expect(found.map((item) => [item.what, item.value])).toEqual([["Column", "doing"], ["State", "doing"], ["Card type", "bug"], ["Template", "t9"]]);
    const chosen = Object.fromEntries(found.map((item, i) => [item.id, [NONE, "running", "trial", NONE][i]]));
    const copy = copyDraft(def, "Copy", ["old_copy"], target, chosen, boards);
    expect(copy).toMatchObject({
      key: "old_copy_2", enabled: false,
      conditions: [{ type: "or", children: [{ type: "state_in", value: ["running"] }, { type: "tag_present", value: "doing" }] }],
    });
    expect(copy.trigger.config).toEqual({ board_id: "b2" });
    expect(copy.actions[0].config).toEqual({ title: "x", board_id: "b2", type_key: "trial" });
    expect(copy.execution_policy).toEqual(def.execution_policy);
  });
});
