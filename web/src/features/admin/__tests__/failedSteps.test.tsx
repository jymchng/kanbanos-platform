import { cleanup, render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { MemoryRouter } from "react-router-dom";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import type { FailedSteps, StepFailures } from "@/lib/api";
import { FailedStepsNotice } from "@/features/shell/FailedStepsNotice";
import { FailedStepsCard } from "../FailedStepsCard";

vi.mock("@/lib/api", async (importOriginal) => ({
  ...(await importOriginal<typeof import("@/lib/api")>()),
  getMe: vi.fn(async () => ({ identity: { id: "u1" }, memberships: [{ id: "m", resource_type: "tenant", role_keys: [myRole] }] })),
  listRoles: vi.fn(async () => [{ key: "admin", permissions: ["configure"] }, { key: "viewer", permissions: ["view"] }]),
  getFailedSteps: vi.fn(),
  changeFailedSteps: vi.fn(),
}));
import { changeFailedSteps, getFailedSteps, listRoles } from "@/lib/api";

let myRole = "admin";
const row = (extra: Partial<StepFailures>): StepFailures => ({
  step: "notification", event_type: "task.assigned", given_up: 0, retrying: 0,
  last_error: 'database: relation "notification_mutes" does not exist', first_at: "2026-12-22T10:00:00Z", last_at: "2026-12-23T10:00:00Z", ...extra,
});
const answer = (failures: StepFailures[], missing_schema: string[] = []): FailedSteps => ({ failures, missing_schema });

const show = () => render(
  <QueryClientProvider client={new QueryClient()}>
    <MemoryRouter><FailedStepsNotice workspaceId="w1" /><FailedStepsCard /></MemoryRouter>
  </QueryClientProvider>,
);

beforeEach(() => {
  myRole = "admin";
  vi.mocked(getFailedSteps).mockReset();
  vi.mocked(changeFailedSteps).mockReset();
});
afterEach(cleanup);

describe("failed steps", () => {
  it("tells an administrator and starts them again", async () => {
    vi.mocked(getFailedSteps).mockResolvedValue(answer([row({ given_up: 3, retrying: 1 }), row({ step: "webhook", retrying: 2 })]));
    show();
    expect((await screen.findByText("3 rules, notifications or webhooks did not run.")).textContent).toBeTruthy();
    expect(screen.getByRole("link", { name: "See what failed" }).getAttribute("href")).toBe("/workspaces/w1/settings#failed-steps");
    expect(screen.getByText(/3 given up, 1 still being tried/)).toBeTruthy();
    expect(screen.getAllByText(/notification_mutes/).length).toBe(2);
    expect(screen.getAllByRole("button").length).toBe(2); // none for what is still being tried

    vi.mocked(changeFailedSteps).mockResolvedValue({ count: 3 });
    vi.mocked(getFailedSteps).mockResolvedValue(answer([row({ retrying: 4 })]));
    await userEvent.click(screen.getByRole("button", { name: "Try again: Notifications for task.assigned" }));
    expect(vi.mocked(changeFailedSteps).mock.calls[0]).toMatchObject(["retry", { step: "notification", event_type: "task.assigned" }]);
    expect(document.activeElement).toBe(await screen.findByText("3 will be tried again within a minute."));
    expect(await screen.findByText(/^4 still being tried/)).toBeTruthy();
    expect(screen.queryByRole("link")).toBeNull();
  });

  it("asks before it removes, and reports a refusal", async () => {
    vi.mocked(getFailedSteps).mockResolvedValue(answer([row({ given_up: 3 })]));
    show();
    await userEvent.click(await screen.findByRole("button", { name: "Remove: Notifications for task.assigned" }));
    expect(screen.getByRole("dialog").textContent).toContain("3 will never run");
    expect(changeFailedSteps).not.toHaveBeenCalled();
    vi.mocked(changeFailedSteps).mockRejectedValue(new Error("no"));
    await userEvent.click(screen.getByRole("button", { name: "Remove" }));
    expect((await screen.findByRole("alert")).textContent).toBe("Nothing was changed. no");
    expect(vi.mocked(changeFailedSteps).mock.calls[0]?.[0]).toBe("dismiss");
  });

  it("names what the database lacks", async () => {
    vi.mocked(getFailedSteps).mockResolvedValue(answer([], ["table notification_mutes"]));
    show();
    expect(await screen.findByText(/The database is not up to date/)).toBeTruthy();
    expect(screen.getByText("table notification_mutes")).toBeTruthy();
  });

  it("shows nothing when all is well", async () => {
    vi.mocked(getFailedSteps).mockResolvedValue(answer([]));
    const { container } = show();
    await vi.waitFor(() => expect(getFailedSteps).toHaveBeenCalled());
    expect(container.textContent).toBe("");
  });

  it("does not ask for somebody who may not configure", async () => {
    myRole = "viewer";
    vi.mocked(listRoles).mockClear();
    show();
    await vi.waitFor(() => expect(listRoles).toHaveBeenCalled());
    await new Promise((resolve) => setTimeout(resolve, 50));
    expect(getFailedSteps).not.toHaveBeenCalled();
  });
});
