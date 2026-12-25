import type { ReactNode } from "react";
import { fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { MemoryRouter } from "react-router-dom";
import { beforeEach, describe, expect, it, vi } from "vitest";
import AutomationsPage, { CreateAutomationDialog } from "../AutomationsPage";

const mocks = vi.hoisted(() => ({
  post: vi.fn(),
  getRoutingRuleSchema: vi.fn(),
  getAutomationCatalog: vi.fn(),
  listAutomations: vi.fn(),
  getMe: vi.fn().mockResolvedValue({ memberships: [] }),
  listRoles: vi.fn().mockResolvedValue([]),
}));

vi.mock("@/lib/api", async (importOriginal) => {
  const actual = await importOriginal<typeof import("@/lib/api")>();
  return { ...actual, ...mocks, api: { ...actual.api, post: mocks.post } };
});

const catalog = {
  triggers: [
    { type: "task_assigned", description: "", about_card: true },
    { type: "agent_execution_failed", description: "", about_card: false },
  ],
  actions: [
    { type: "assign_user", description: "", needs_card: true, config: [{ key: "identity_id", description: "ID of the person", required: true }] },
    { type: "send_notification", description: "", needs_card: false, config: [] },
  ],
};

const options = (select: HTMLElement) => within(select).getAllByRole("option").map((o) => o.textContent);

const wrapper = ({ children }: { children: ReactNode }) => (
  <QueryClientProvider client={new QueryClient()}>{children}</QueryClientProvider>
);

beforeEach(() => {
  vi.clearAllMocks();
  mocks.getRoutingRuleSchema.mockResolvedValue({});
  mocks.getAutomationCatalog.mockResolvedValue(catalog);
});

describe("automation types", () => {
  it("offers only the server's types, and card actions only for card triggers", async () => {
    render(<CreateAutomationDialog onClose={vi.fn()} onCreated={vi.fn()} />, { wrapper });
    const trigger = screen.getByLabelText("Trigger type");
    await waitFor(() => expect((trigger as HTMLSelectElement).disabled).toBe(false));
    expect(options(trigger)).toEqual(["task_assigned", "agent_execution_failed"]);

    const action = screen.getByLabelText("Action 1 type") as HTMLSelectElement;
    expect(options(action)).toEqual(["assign_user", "send_notification"]);
    fireEvent.change(action, { target: { value: "assign_user" } });
    expect(screen.getByText(/ID of the person/).textContent).toContain("identity_id (required)");
    expect(screen.getByLabelText("Action 1 config").getAttribute("placeholder")).toBe('{"identity_id":"..."}');

    fireEvent.change(trigger, { target: { value: "agent_execution_failed" } });
    expect(options(action)).toEqual(["send_notification"]);
    expect(action.value).toBe("send_notification");
  });

  it("blocks creation when the list cannot be loaded", async () => {
    mocks.getAutomationCatalog.mockRejectedValue(new Error("offline"));
    render(<CreateAutomationDialog onClose={vi.fn()} onCreated={vi.fn()} />, { wrapper });
    expect((await screen.findByRole("alert")).textContent).toContain("offline");
    expect((screen.getByRole("button", { name: "Create" }) as HTMLButtonElement).disabled).toBe(true);
  });

  it("shows why an existing rule cannot run and still lets it be disabled", async () => {
    mocks.listAutomations.mockResolvedValue([{
      id: "a1", tenant_id: "t1", key: "old", name: "Old rule", enabled: true,
      trigger: { type: "scheduled" }, actions: [{ type: "create_task" }],
      problems: ['trigger type "scheduled" is not supported', 'actions[0]: action type "create_task" is not supported'],
    }]);
    render(
      <QueryClientProvider client={new QueryClient()}>
        <MemoryRouter><AutomationsPage /></MemoryRouter>
      </QueryClientProvider>,
    );
    expect(await screen.findByText("This rule cannot run as configured")).toBeTruthy();
    expect(screen.getByText('trigger type "scheduled" is not supported')).toBeTruthy();
    expect(screen.getByText("cannot run")).toBeTruthy();
    expect((screen.getByRole("button", { name: "Disable" }) as HTMLButtonElement).disabled).toBe(false);
  });
});
