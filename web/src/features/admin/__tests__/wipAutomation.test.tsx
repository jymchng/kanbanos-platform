import { render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { MemoryRouter } from "react-router-dom";
import { beforeEach, describe, expect, it, vi } from "vitest";
import AutomationsPage, { CreateAutomationDialog } from "../AutomationsPage";

const mocks = vi.hoisted(() => ({
  post: vi.fn(),
  dryRunWIPAutomation: vi.fn(),
  getAutomation: vi.fn(),
  getAutomationCatalog: vi.fn(),
  getIdentity: vi.fn(),
  getMe: vi.fn(),
  getRoutingRuleSchema: vi.fn(),
  listAutomations: vi.fn(),
  listBoards: vi.fn(),
  listRoles: vi.fn(),
  listRoutingAudit: vi.fn(),
  searchIdentities: vi.fn(),
}));

vi.mock("@/lib/api", async (importOriginal) => {
  const actual = await importOriginal<typeof import("@/lib/api")>();
  return { ...actual, ...mocks, api: { ...actual.api, post: mocks.post } };
});

const rule = {
  id: "a1", tenant_id: "t1", workspace_id: "w1", key: "wip", name: "Too much", enabled: true, version: 1, conditions: [],
  trigger: { type: "wip_limit_exceeded", config: { board_id: "b1", column_key: "doing" } },
  actions: [{ type: "assign_user", config: { identity_id: "gone" } }],
  execution_policy: {},
  problems: ['trigger wip_limit_exceeded: board "Team board" is archived', "actions[0]: assign_user action: identity gone does not exist"],
};

beforeEach(() => {
  vi.clearAllMocks();
  mocks.getRoutingRuleSchema.mockResolvedValue({});
  mocks.getAutomationCatalog.mockResolvedValue({
    triggers: ["task_assigned", "wip_limit_exceeded"].map((type) => ({ type, description: "", about_card: true })),
    actions: [
      { type: "add_tag", description: "", needs_card: true, config: [{ key: "tag_key", description: "Tag", required: true }] },
      { type: "assign_user", description: "", needs_card: true, config: [{ key: "identity_id", description: "ID", required: true }] },
    ],
  });
  mocks.listBoards.mockResolvedValue([
    { id: "b1", name: "Team board", columns: [{ key: "todo", label: "To do" }, { key: "doing", label: "Doing", wip_limit: 3 }] },
    { id: "b2", name: "Free board", columns: [{ key: "todo", label: "To do" }] },
  ]);
  mocks.searchIdentities.mockResolvedValue({ items: [{ id: "bot", display_name: "Build agent" }], hasMore: false });
  mocks.getIdentity.mockImplementation((id: string) =>
    id === "bot" ? Promise.resolve({ id, display_name: "Build agent" }) : Promise.reject(new Error("not found")));
  mocks.getMe.mockResolvedValue({ identity: {}, memberships: [{ resource_type: "tenant", role_keys: ["tenant_admin"] }] });
  mocks.listRoles.mockResolvedValue([{ key: "tenant_admin", permissions: ["configure"] }]);
  mocks.listRoutingAudit.mockResolvedValue({ items: [], total: 0 });
  mocks.listAutomations.mockResolvedValue([rule]);
  mocks.getAutomation.mockResolvedValue(rule);
});

function show(what: React.ReactNode) {
  render(
    <QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}>
      <MemoryRouter>{what}</MemoryRouter>
    </QueryClientProvider>,
  );
}

describe("WIP limit rules", () => {
  it("picks the board, the column and the assignee", async () => {
    const user = userEvent.setup();
    show(<CreateAutomationDialog onClose={vi.fn()} onCreated={vi.fn()} />);
    const trigger = screen.getByLabelText("Trigger type") as HTMLSelectElement;
    await waitFor(() => expect(trigger.disabled).toBe(false));
    await user.type(screen.getByLabelText("Key (stable identifier)"), "wip");
    await user.type(screen.getByLabelText("Name"), "Too much");
    await user.selectOptions(trigger, "wip_limit_exceeded");
    const limit = within(screen.getByRole("group", { name: "WIP limit" }));
    await limit.findByRole("option", { name: "Team board" });
    expect(limit.queryByLabelText("Column")).toBeNull();
    await user.selectOptions(limit.getByLabelText("Board"), "b2");
    expect(limit.getByText(/No column of this board has a WIP limit/)).toBeTruthy();
    await user.selectOptions(limit.getByLabelText("Board"), "b1");
    expect(limit.queryByRole("option", { name: /To do/ })).toBeNull();
    await user.selectOptions(limit.getByLabelText("Column"), "Doing (limit 3)");

    await user.selectOptions(screen.getByLabelText("Action 1 type"), "assign_user");
    const assign = within(screen.getByRole("group", { name: "Action 1: assignee" }));
    await user.selectOptions(assign.getByLabelText("Assign"), "The card's reporter");
    expect(assign.queryByLabelText("Search assignees")).toBeNull();
    await user.click(screen.getByRole("button", { name: "Create" }));
    await waitFor(() => expect(mocks.post).toHaveBeenCalledTimes(1));
    expect(mocks.post.mock.calls[0][1]).toMatchObject({
      trigger: { type: "wip_limit_exceeded", config: { board_id: "b1", column_key: "doing" } },
      actions: [{ type: "assign_user", config: { identity_id: "reporter" } }],
    });

    await user.selectOptions(assign.getByLabelText("Assign"), "A person or agent");
    await user.click(await assign.findByRole("button", { name: "Build agent" }));
    expect(await assign.findByText("Selected: Build agent")).toBeTruthy();
    await user.click(screen.getByRole("button", { name: "Create" }));
    await waitFor(() => expect(mocks.post).toHaveBeenCalledTimes(2));
    expect(mocks.post.mock.calls[1][1]).toMatchObject({ actions: [{ type: "assign_user", config: { identity_id: "bot" } }] });
  });

  it("shows problems at the board and at the assignee until they change", async () => {
    const user = userEvent.setup();
    show(<AutomationsPage />);
    await user.click(await screen.findByRole("button", { name: "Edit" }));
    const describedBy = (element: HTMLElement) =>
      (element.getAttribute("aria-describedby") ?? "").split(" ").map((id) => document.getElementById(id)?.textContent).join(" ");
    const limit = await screen.findByRole("group", { name: "WIP limit" });
    const assign = screen.getByRole("group", { name: "Action 1: assignee" });
    expect(describedBy(limit)).toContain("is archived");
    expect(describedBy(assign)).toContain("does not exist");

    await within(limit).findByRole("option", { name: "Free board" });
    await user.selectOptions(within(limit).getByLabelText("Board"), "b2");
    await user.click(await within(assign).findByRole("button", { name: "Build agent" }));
    const dialog = within(screen.getByRole("dialog"));
    expect(dialog.queryByText(/is archived/)).toBeNull();
    expect(dialog.queryByText(/does not exist/)).toBeNull();
  });

  it("previews how full the watched columns are", async () => {
    const user = userEvent.setup();
    mocks.dryRunWIPAutomation.mockResolvedValue({
      automation_id: "a1", total: 2, over: 1, truncated: false,
      columns: [
        { board_id: "b1", board_name: "Team board", column_key: "doing", column_label: "Doing", count: 4, limit: 3, over: true },
        { board_id: "b1", board_name: "Team board", column_key: "review", column_label: "Review", count: 1, limit: 2, over: false },
      ],
    });
    show(<AutomationsPage />);
    await user.click(await screen.findByRole("button", { name: "Run dry run" }));
    const [doing, review] = within(await screen.findByRole("list", { name: "Watched columns" })).getAllByRole("listitem");
    expect(doing.textContent).toContain("Team board: Doing4 of 3Over the limit");
    expect(review.textContent).toContain("1 of 2Runs when 2 more arrive");
    expect(mocks.dryRunWIPAutomation).toHaveBeenCalledWith("a1");
  });
});
