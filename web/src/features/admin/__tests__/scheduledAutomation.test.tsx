import { fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { beforeEach, describe, expect, it, vi } from "vitest";
import { CreateAutomationDialog } from "../AutomationsPage";

const mocks = vi.hoisted(() => ({
  post: vi.fn(),
  getAutomationCatalog: vi.fn(),
  getRoutingRuleSchema: vi.fn(),
  previewSchedule: vi.fn(),
  listBoards: vi.fn(),
  listTaskTypes: vi.fn(),
  listCardTemplates: vi.fn(),
  listTags: vi.fn(),
  searchIdentities: vi.fn(),
}));

vi.mock("@/lib/api", async (importOriginal) => {
  const actual = await importOriginal<typeof import("@/lib/api")>();
  return { ...actual, ...mocks, api: { ...actual.api, post: mocks.post } };
});

const createTask = { type: "create_task", description: "", needs_card: false, not_with: ["task_stale"], config: [] };
const notify = { type: "send_notification", description: "", needs_card: false, config: [] };

beforeEach(() => {
  vi.clearAllMocks();
  mocks.getRoutingRuleSchema.mockResolvedValue({});
  mocks.getAutomationCatalog.mockResolvedValue({
    triggers: ["task_assigned", "task_stale", "scheduled"].map((type) => ({ type, description: "", about_card: type !== "scheduled" })),
    actions: [notify, createTask],
  });
  mocks.previewSchedule.mockResolvedValue({ next_runs: ["2026-03-27T09:00:00+01:00", "2026-03-30T09:00:00+02:00"] });
  mocks.listBoards.mockResolvedValue([{ id: "b1", name: "Team board", workspace_id: "w1" }]);
  mocks.listTaskTypes.mockResolvedValue([{ key: "task", name: "Task", active: true }]);
  mocks.listCardTemplates.mockResolvedValue([{ id: "t1", name: "Release", active: true }, { id: "t2", name: "Old", active: false }]);
  mocks.listTags.mockResolvedValue([{ key: "ops" }]);
  mocks.searchIdentities.mockResolvedValue({ items: [{ id: "p1", display_name: "Bob" }], hasMore: false });
});

async function openForm() {
  render(
    <QueryClientProvider client={new QueryClient()}>
      <CreateAutomationDialog onClose={vi.fn()} onCreated={vi.fn()} />
    </QueryClientProvider>,
  );
  const trigger = screen.getByLabelText("Trigger type") as HTMLSelectElement;
  await waitFor(() => expect(trigger.disabled).toBe(false));
  return trigger;
}

describe("scheduled rules", () => {
  it("creates a weekly card, with the next runs in the rule's time zone", async () => {
    const user = userEvent.setup();
    const trigger = await openForm();
    fireEvent.change(screen.getByLabelText("Key (stable identifier)"), { target: { value: "review" } });
    fireEvent.change(screen.getByLabelText("Name"), { target: { value: "Review" } });
    await user.selectOptions(trigger, "scheduled");
    expect(screen.getByRole("group", { name: "Schedule" })).toBeTruthy();
    expect(screen.queryByRole("heading", { name: "Conditions" })).toBeNull();

    // The keyboard reaches and changes the days.
    const friday = screen.getByLabelText("Fri");
    friday.focus();
    await user.keyboard(" ");
    fireEvent.change(screen.getByLabelText("Time"), { target: { value: "08:30" } });
    fireEvent.change(screen.getByLabelText("Time zone"), { target: { value: "Europe/Berlin" } });
    const schedule = { frequency: "weekly", weekdays: ["mon", "fri"], time: "08:30", timezone: "Europe/Berlin" };
    await waitFor(() => expect(mocks.previewSchedule).toHaveBeenLastCalledWith(schedule, expect.anything()));
    await waitFor(() => expect(screen.getAllByText(/09:00/)).toHaveLength(2));

    await user.selectOptions(screen.getByLabelText("Action 1 type"), "create_task");
    const card = within(screen.getByRole("group", { name: "Action 1: new card" }));
    fireEvent.change(card.getByLabelText("Title"), { target: { value: "Weekly review" } });
    await card.findByRole("option", { name: "Team board" });
    await user.selectOptions(card.getByLabelText("Board"), "b1");
    await card.findByRole("option", { name: "Release" });
    expect(card.queryByRole("option", { name: "Old" })).toBeNull();
    await user.selectOptions(card.getByLabelText("Card type"), "task");
    fireEvent.change(card.getByLabelText(/^Tags/), { target: { value: "ops, " } });
    await user.click(await card.findByRole("button", { name: "Bob" }));
    expect(mocks.searchIdentities).toHaveBeenCalledWith(expect.objectContaining({ type: "human" }), expect.anything());

    await user.click(screen.getByRole("button", { name: "Create" }));
    await waitFor(() => expect(mocks.post).toHaveBeenCalled());
    expect(mocks.post.mock.calls[0][1]).toMatchObject({
      trigger: { type: "scheduled", config: schedule },
      conditions: [],
      actions: [{
        type: "create_task",
        config: { title: "Weekly review", board_id: "b1", type_key: "task", tags: ["ops"], assignee_ids: ["p1"] },
      }],
    });
  });

  it("shows why a schedule is refused and drops it with the trigger", async () => {
    const user = userEvent.setup();
    const trigger = await openForm();
    mocks.previewSchedule.mockRejectedValue(new Error('cron "0 0 30 2 *" never comes'));
    await user.selectOptions(trigger, "scheduled");
    await user.selectOptions(screen.getByLabelText("Repeats"), "cron");
    fireEvent.change(screen.getByLabelText(/^Cron expression/), { target: { value: "0 0 30 2 *" } });
    expect(await screen.findByText(/never comes/)).toBeTruthy();

    await user.selectOptions(trigger, "task_stale");
    expect((screen.getByLabelText("Trigger config (JSON, optional)") as HTMLTextAreaElement).value).toBe("");
    const action = within(screen.getByLabelText("Action 1 type"));
    expect(action.getAllByRole("option").map((o) => o.textContent)).toEqual(["send_notification"]);
  });
});
