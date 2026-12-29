import { act, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { MemoryRouter } from "react-router-dom";
import { beforeEach, describe, expect, it, vi } from "vitest";
import { ApiError } from "@/lib/api";
import AutomationsPage from "../AutomationsPage";
import { sortProblems } from "../automationEdit";

const mocks = vi.hoisted(() => ({
  put: vi.fn(),
  del: vi.fn(),
  getAutomation: vi.fn(),
  getAutomationCatalog: vi.fn(),
  getMe: vi.fn(),
  getRoutingRuleSchema: vi.fn(),
  listAutomations: vi.fn(),
  listAutomationRuns: vi.fn(),
  listAutomationAlerts: vi.fn(),
  getAutomationAlertState: vi.fn(),
  listPolicyRules: vi.fn(),
  listRoles: vi.fn(),
  listRoutingAudit: vi.fn(),
}));

vi.mock("@/lib/api", async (importOriginal) => {
  const actual = await importOriginal<typeof import("@/lib/api")>();
  return { ...actual, ...mocks, api: { ...actual.api, put: mocks.put, del: mocks.del } };
});

const group = { type: "or", children: [{ type: "field", field: "priority", op: "equals", value: "high" }, { type: "tag_present", value: "bug" }] };
const rule = {
  id: "a1", tenant_id: "t1", workspace_id: "w1", key: "notify", name: "Notify", description: "Tell someone", enabled: true,
  trigger: { type: "task_assigned", config: { x: 1 } },
  conditions: [group, { type: "tag_present", value: "123" }],
  actions: [{ type: "send_notification", config: { identity_id: "p1" } }],
  execution_policy: {
    max_runs_per_hour: 5, debounce: "10s", stop_on_action_error: true, alert_channels: ["email"],
    alert_cooldown: "30m", quiet_hours: { start: "22:00", end: "07:00" },
  },
  version: 3, problems: [] as string[],
};
const other = { ...rule, id: "a2", key: "other", name: "Other", version: 7 };
const broken = {
  ...rule, trigger: { type: "task_assigned" }, conditions: [],
  actions: [{ type: "send_notification" }, { type: "create_task" }],
  problems: ['actions[1]: action type "create_task" is not supported'],
};
const stale = () => new ApiError("automation was modified concurrently", "concurrency_conflict", 409);

function signInAs(role: string, resourceType = "tenant") {
  mocks.getMe.mockResolvedValue({ identity: {}, memberships: [{ resource_type: resourceType, role_keys: [role] }] });
}

async function openPage(rules: unknown[] = [rule]) {
  mocks.listAutomations.mockResolvedValue(rules);
  render(
    <QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}>
      <MemoryRouter><AutomationsPage /></MemoryRouter>
    </QueryClientProvider>,
  );
  await screen.findByRole("button", { name: "View runs" });
}

/** Clicks as a keyboard or mouse user does: the button has focus first. */
async function press(name: string) {
  const button = await screen.findByRole("button", { name });
  button.focus();
  fireEvent.click(button);
  return button;
}

async function openForm() {
  const opener = await press("Edit");
  await screen.findByLabelText("Name");
  return opener;
}

beforeEach(() => {
  vi.resetAllMocks();
  signInAs("tenant_admin");
  mocks.listRoles.mockResolvedValue([{ key: "tenant_admin", permissions: ["configure"] }, { key: "member", permissions: ["edit"] }]);
  mocks.listPolicyRules.mockResolvedValue([]);
  mocks.getRoutingRuleSchema.mockResolvedValue({});
  mocks.listRoutingAudit.mockResolvedValue({ items: [], total: 0 });
  mocks.getAutomation.mockResolvedValue(rule);
  mocks.put.mockResolvedValue({ data: rule });
  mocks.del.mockResolvedValue({ data: { deleted: true } });
  mocks.getAutomationCatalog.mockResolvedValue({
    triggers: [{ type: "task_assigned", about_card: true }, { type: "agent_execution_failed", about_card: false }],
    actions: [
      { type: "send_notification", needs_card: false, config: [] },
      { type: "add_tag", needs_card: true, config: [{ key: "tag_key", description: "Tag", required: true }] },
    ],
  });
});

describe("editing an automation rule", () => {
  it("fills the form and keeps what it cannot show", async () => {
    await openPage();
    const opener = await openForm();
    const value = (label: string | RegExp) => (screen.getByLabelText(label) as HTMLInputElement).value;
    expect([value("Name"), value("Description"), value("Trigger type"), value("Max runs per hour (optional)")])
      .toEqual(["Notify", "Tell someone", "task_assigned", "5"]);
    expect(value("Alert cooldown (optional, e.g. 30m)")).toBe("30m");
    expect(value("Quiet hours start (HH:MM)")).toBe("22:00");
    expect((screen.getByLabelText("email") as HTMLInputElement).checked).toBe(true);
    expect(JSON.parse(value("Action 1 config"))).toEqual({ identity_id: "p1" });
    expect((screen.getByLabelText(/^Key/) as HTMLInputElement).readOnly).toBe(true);
    expect(screen.getByLabelText("Condition 1 group").textContent).toContain('"tag_present"');
    expect(document.activeElement).toBe(screen.getByLabelText("Name"));

    fireEvent.change(screen.getByLabelText("Name"), { target: { value: "Renamed" } });
    fireEvent.change(screen.getByLabelText("Max runs per hour (optional)"), { target: { value: "" } });
    fireEvent.click(screen.getByRole("button", { name: "Save" }));

    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
    const { max_runs_per_hour: _cleared, ...policy } = rule.execution_policy;
    expect(mocks.put).toHaveBeenCalledWith("/automations/a1", {
      name: "Renamed", description: rule.description, enabled: true, trigger: rule.trigger,
      conditions: rule.conditions, actions: rule.actions, execution_policy: policy,
      expected_version: rule.version,
    });
    expect(screen.getByRole("status").textContent).toContain("Renamed");
    expect(document.activeElement).toBe(opener);
  });

  it("leads from the marker to the field with the problem", async () => {
    mocks.getAutomation.mockResolvedValue(broken);
    await openPage([broken]);
    await press("Fix this rule");
    const action = (await screen.findByLabelText("Action 2 type")) as HTMLSelectElement;
    await waitFor(() => expect(document.activeElement).toBe(action));
    expect(action.selectedOptions[0].textContent).toBe("create_task (not available)");
    expect(document.getElementById(action.getAttribute("aria-describedby")!)?.textContent).toContain("is not supported");
    expect(screen.getByLabelText("Action 1 type").getAttribute("aria-invalid")).toBeNull();

    fireEvent.change(action, { target: { value: "add_tag" } });
    expect(action.getAttribute("aria-invalid")).toBeNull();
    expect(within(screen.getByRole("dialog")).queryByText(/is not supported/)).toBeNull();

    // Saving removes the marker and its button, so focus goes to Edit.
    mocks.listAutomations.mockResolvedValue([rule]);
    fireEvent.click(screen.getByRole("button", { name: "Save" }));
    await waitFor(() => expect(screen.queryByRole("button", { name: "Fix this rule" })).toBeNull());
    await waitFor(() => expect(document.activeElement).toBe(screen.getByRole("button", { name: "Edit" })));
  });

  it("keeps the actions of an existing rule when its trigger changes", async () => {
    mocks.getAutomation.mockResolvedValue({ ...rule, actions: [{ type: "add_tag", config: { tag_key: "bug" } }] });
    await openPage();
    await openForm();
    fireEvent.change(screen.getByLabelText("Trigger type"), { target: { value: "agent_execution_failed" } });
    expect((screen.getByLabelText("Action 1 type") as HTMLSelectElement).selectedOptions[0].textContent).toBe("add_tag (not available)");
    expect((screen.getByLabelText("Action 1 config") as HTMLTextAreaElement).value).toContain("bug");
  });

  it("does not overwrite someone else's change silently", async () => {
    await openPage();
    await openForm();
    const theirs = { ...rule, name: "Theirs", enabled: false, version: 4 };
    mocks.put.mockRejectedValueOnce(stale());
    mocks.getAutomation.mockResolvedValue(theirs);
    fireEvent.change(screen.getByLabelText("Name"), { target: { value: "Mine" } });
    fireEvent.click(screen.getByRole("button", { name: "Save" }));
    expect((await screen.findByRole("alert")).textContent).toContain("(name, enabled or disabled)");
    expect((screen.getByLabelText("Name") as HTMLInputElement).value).toBe("Mine");

    fireEvent.click(screen.getByRole("button", { name: "Replace theirs with mine" }));
    await waitFor(() => expect(mocks.put).toHaveBeenCalledTimes(2));
    // The form does not show `enabled`, so their value stays.
    expect(mocks.put.mock.calls[1][1]).toMatchObject({ name: "Mine", enabled: false, expected_version: theirs.version });
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
  });

  it("can load the other version instead", async () => {
    await openPage();
    const opener = await openForm();
    mocks.put.mockRejectedValueOnce(stale());
    mocks.getAutomation.mockResolvedValue({ ...rule, name: "Theirs", version: 4 });
    fireEvent.click(screen.getByRole("button", { name: "Save" }));
    fireEvent.click(await screen.findByRole("button", { name: "Discard my changes and load theirs" }));
    expect((screen.getByLabelText("Name") as HTMLInputElement).value).toBe("Theirs");
    expect(screen.queryByRole("alert")).toBeNull();
    fireEvent.keyDown(window, { key: "Escape" });
    expect(document.activeElement).toBe(opener);
  });

  it("shows a server error in the form and keeps the input", async () => {
    mocks.put.mockRejectedValue(new ApiError("alert recipient is not a UUID", "validation_error", 400));
    await openPage();
    await openForm();
    fireEvent.change(screen.getByLabelText("Name"), { target: { value: "Typed" } });
    fireEvent.click(screen.getByRole("button", { name: "Save" }));
    expect((await within(screen.getByRole("dialog")).findByRole("alert")).textContent).toContain("not a UUID");
    expect((screen.getByLabelText("Name") as HTMLInputElement).value).toBe("Typed");
  });

  it("shows loading, then a load error with a retry", async () => {
    let fail!: (e: Error) => void;
    mocks.getAutomation.mockReturnValueOnce(new Promise((_, reject) => { fail = reject; }));
    await openPage();
    await press("Edit");
    expect(screen.getByRole("dialog").textContent).toContain("Loading rule");
    await act(async () => fail(new Error("offline")));
    expect(screen.getByRole("alert").textContent).toContain("offline");
    fireEvent.click(screen.getByRole("button", { name: "Try again" }));
    expect(await screen.findByLabelText("Name")).toBeTruthy();
  });
});

describe("other writes to a rule", () => {
  it("enables and disables without dropping parts, and reloads a stale rule", async () => {
    await openPage();
    mocks.put.mockRejectedValueOnce(stale());
    fireEvent.click(screen.getByRole("button", { name: "Disable" }));
    expect((await screen.findByRole("alert")).textContent).toContain("nothing was saved");
    expect(mocks.put.mock.calls[0][1]).toEqual({
      name: rule.name, description: rule.description, enabled: false, trigger: rule.trigger, conditions: rule.conditions,
      actions: rule.actions, execution_policy: rule.execution_policy, expected_version: rule.version,
    });
    expect(mocks.listAutomations).toHaveBeenCalledTimes(2);
  });

  it("saves routing to the rule on screen and keeps the rest of its policy", async () => {
    await openPage([rule, other]);
    fireEvent.click(screen.getByRole("button", { name: "View routing" }));
    fireEvent.click(screen.getByRole("button", { name: /^Other/ }));
    expect(screen.queryByRole("button", { name: "Save routing" })).toBeNull();
    fireEvent.click(screen.getByRole("button", { name: "View routing" }));
    fireEvent.click(await screen.findByRole("button", { name: "Save routing" }));
    await waitFor(() => expect(mocks.put).toHaveBeenCalled());
    expect(mocks.put.mock.calls[0]).toMatchObject(["/automations/a2", {
      name: "Other", expected_version: other.version, conditions: rule.conditions,
      execution_policy: { ...rule.execution_policy, alert_routing: [], alert_fallback_recipients: [] },
    }]);
  });
});

describe("deleting an automation rule", () => {
  it("names the rule and its history, and moves focus to the list", async () => {
    await openPage([rule, other]);
    const opener = await press("Delete");
    const dialog = screen.getByRole("dialog");
    expect(dialog.textContent).toContain("Notify");
    expect(dialog.textContent).toContain("Its run history, alert history and routing audit are deleted with it");
    expect(document.activeElement).toBe(within(dialog).getByRole("button", { name: "Cancel" }));
    fireEvent.keyDown(window, { key: "Escape" });
    expect(document.activeElement).toBe(opener);
    expect(mocks.del).not.toHaveBeenCalled();

    await press("Delete");
    mocks.del.mockRejectedValueOnce(new Error("offline"));
    fireEvent.click(screen.getByRole("button", { name: "Delete rule" }));
    expect((await within(screen.getByRole("dialog")).findByRole("alert")).textContent).toContain("offline");

    mocks.listAutomations.mockResolvedValue([other]);
    fireEvent.click(screen.getByRole("button", { name: "Delete rule" }));
    await waitFor(() => expect(document.activeElement?.textContent).toContain("Rules (1)"));
    expect(mocks.del).toHaveBeenCalledWith("/automations/a1?expected_version=3");
    expect(screen.getByRole("status").textContent).toContain('"Notify" deleted');
  });
});

it("warns before deleting a rule that someone else changed", async () => {
  await openPage();
  await press("Delete");
  mocks.del.mockRejectedValueOnce(stale());
  mocks.getAutomation.mockResolvedValue({ ...rule, name: "Theirs", version: 4 });
  fireEvent.click(screen.getByRole("button", { name: "Delete rule" }));
  const dialog = screen.getByRole("dialog");
  expect((await within(dialog).findByRole("alert")).textContent)
    .toContain("Someone else changed this rule after you opened it (name). Nothing was deleted.");
  expect(dialog.textContent).toContain("Delete Theirs");
  fireEvent.click(screen.getByRole("button", { name: "Delete rule" }));
  await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
  expect(mocks.del).toHaveBeenLastCalledWith("/automations/a1?expected_version=4");
});

describe("without the configure permission", () => {
  it.each([["member", "tenant"], ["tenant_admin", "workspace"]])("%s on a %s can read but change nothing", async (role, resource) => {
    signInAs(role, resource);
    await openPage([broken]);
    expect((await screen.findByText(/^Changing or testing rules needs/)).textContent).toContain("configure permission for the whole tenant");
    for (const name of ["New rule", "Edit", "Delete", "Disable", "Fix this rule", "Routing simulator"]) {
      expect(screen.queryByRole("button", { name })).toBeNull();
    }
    expect(screen.getByText("This rule cannot run as configured")).toBeTruthy();

    fireEvent.click(screen.getByRole("button", { name: "View routing" }));
    expect((screen.getByLabelText(/^Alert routing rules/) as HTMLTextAreaElement).readOnly).toBe(true);
    expect(screen.queryByRole("button", { name: "Save routing" })).toBeNull();
    expect(mocks.listRoutingAudit).not.toHaveBeenCalled();

    mocks.listAutomationRuns.mockResolvedValue({ items: [{ id: "r1", status: "failed", task_id: "t1", trigger_event: "e", action_results: [{ action_type: "add_tag", status: "failed" }],
      undelivered_alerts: [{ kind: "failed", channel: "webhook", recipient: "0123456789", reason: "non-2xx response (500)" }] }], total: 1 });
    fireEvent.click(screen.getByRole("button", { name: "View runs" }));
    expect(await screen.findByText("Open card")).toBeTruthy();
    expect(screen.getByText("failed alert not delivered by webhook to 01234567: non-2xx response (500)")).toBeTruthy();
    expect(screen.queryByRole("button", { name: "Retry failed" })).toBeNull();
    expect(screen.queryByRole("button", { name: "Replay preview" })).toBeNull();

    mocks.listAutomationAlerts.mockResolvedValue({ items: [], total: 0 });
    mocks.getAutomationAlertState.mockResolvedValue({ status: "open", consecutive_failures: 2 });
    fireEvent.click(screen.getByRole("button", { name: "View alerts" }));
    expect(await screen.findByText("No alert history yet.")).toBeTruthy();
    for (const name of ["Send test alert", "Mute alerts", "Unmute"]) expect(screen.queryByRole("button", { name })).toBeNull();
  });

  it("shows a stale rule's bad threshold or board next to its trigger", () => {
    const threshold = 'task_stale threshold "soon": time: invalid duration "soon"';
    const board = 'task_stale trigger has board_id "x", which is not a board ID';
    expect(sortProblems([threshold, board])).toEqual({ trigger: [threshold, board], actions: new Map(), other: [] });
  });
});
