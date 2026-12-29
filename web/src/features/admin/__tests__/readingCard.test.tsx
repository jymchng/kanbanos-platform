import { cleanup, render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { ApiError, type ReadingLoss, type ReadingSetting } from "@/lib/api";
import { ReadingCard } from "../access/ReadingCard";

vi.mock("@/lib/api", async (importOriginal) => ({
  ...(await importOriginal<typeof import("@/lib/api")>()),
  getMe: vi.fn(async () => ({ identity: { id: "u1" }, memberships: [{ id: "m", resource_type: "tenant", role_keys: [myRole] }] })),
  listRoles: vi.fn(async () => [{ key: "admin", permissions: ["configure"] }, { key: "viewer", permissions: ["view"] }]),
  listPolicyRules: vi.fn(async () => Object.assign([], { total: 0 })),
  getReading: vi.fn(),
  setReading: vi.fn(),
}));
import { getReading, setReading } from "@/lib/api";

let myRole = "admin";
const loss = (n: number, extra: Partial<ReadingLoss> = {}): ReadingLoss => ({
  identity_id: `p${n}`, name: `Person ${n}`, type: "human", cards: 40, boards: 2, nodes: 5, assigned_cards: 0, sees_nothing: false, ...extra,
});
const affected = [loss(1, { assigned_cards: 7 }), loss(2, { type: "agent", cards: 50, boards: 3, nodes: 8, sees_nothing: true }),
  ...Array.from({ length: 10 }, (_, i) => loss(i + 3))];
const answer = (limit_reading: boolean, who = affected): ReadingSetting => ({
  limit_reading, preview: { cards: 50, boards: 3, nodes: 8, people: 20, sees_all: 4, affected: who },
});

const show = () => render(
  <QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}>
    <ReadingCard tenantId="t1" />
  </QueryClientProvider>,
);

beforeEach(() => {
  myRole = "admin";
  vi.mocked(getReading).mockReset().mockResolvedValue(answer(false));
  vi.mocked(setReading).mockReset().mockResolvedValue();
});
afterEach(cleanup);

describe("the limit on reading", () => {
  it("shows who would lose what, and turns on only after a confirmation with the numbers", async () => {
    const user = userEvent.setup();
    show();
    const limit = await screen.findByRole("switch", { name: "Limit reading to roles", checked: false });
    expect(screen.getByRole("heading", { name: "What turning it on would hide" })).toBeTruthy();
    expect(screen.getByRole("row", { name: /Person 1 7 40 2 5/ })).toBeTruthy();
    expect(screen.getByRole("row", { name: /Person 2 agent sees nothing 0 50 3 8/ })).toBeTruthy();
    expect(screen.queryByText("Person 12")).toBeNull();
    await user.click(screen.getByRole("button", { name: "Show 2 more" }));
    expect(screen.getByText("Person 12")).toBeTruthy();

    limit.focus();
    await user.keyboard("[Space]");
    const dialog = screen.getByRole("dialog", { name: "Limit reading to roles" });
    expect(dialog.textContent).toContain("12 of 20 people and agents will see less than everything.");
    expect(dialog.textContent).toContain("1 of them will see nothing at all.");
    expect(dialog.textContent).toContain("From 1 of them, cards will be hidden that are assigned to them (7 in total).");
    await user.click(within(dialog).getByRole("button", { name: "Cancel" }));
    expect(setReading).not.toHaveBeenCalled();

    await user.click(limit);
    vi.mocked(getReading).mockResolvedValue(answer(true));
    await user.click(screen.getByRole("button", { name: "Limit reading" }));
    expect(setReading).toHaveBeenCalledWith("t1", true);
    const done = await screen.findByText(/Reading is limited to roles now/);
    await waitFor(() => expect(document.activeElement).toBe(done));
    expect(screen.queryByRole("dialog")).toBeNull();
    expect(screen.getByRole("switch", { checked: true })).toBeTruthy();
    expect(screen.getByText("12 of 20 people and agents see less than everything.")).toBeTruthy();
  });

  it("turns off without a question", async () => {
    vi.mocked(getReading).mockResolvedValue(answer(true));
    show();
    await userEvent.click(await screen.findByRole("switch", { checked: true }));
    expect(setReading).toHaveBeenCalledWith("t1", false);
    expect(await screen.findByText("Everybody in this tenant can read everything again.")).toBeTruthy();
  });

  it("says when nobody is affected", async () => {
    vi.mocked(getReading).mockResolvedValue(answer(false, []));
    show();
    expect(await screen.findByText("Nobody loses sight of anything.")).toBeTruthy();
    expect(screen.queryByRole("table")).toBeNull();
  });

  it("shows a failed load with a retry, and a refused change", async () => {
    vi.mocked(getReading).mockRejectedValueOnce(new Error("no answer"));
    show();
    expect((await screen.findByRole("alert")).textContent).toContain("could not be loaded. no answer");
    await userEvent.click(screen.getByRole("button", { name: "Retry" }));
    vi.mocked(setReading).mockRejectedValue(new ApiError("not in this version", "conflict", 409));
    await userEvent.click(await screen.findByRole("switch"));
    await userEvent.click(screen.getByRole("button", { name: "Limit reading" }));
    expect((await screen.findByRole("alert")).textContent).toBe("Nothing was changed. not in this version");
    expect(screen.getByRole("switch", { checked: false })).toBeTruthy();
  });

  it("asks for nothing without the permission", async () => {
    myRole = "viewer";
    show();
    expect((await screen.findByText(/needs the/)).textContent).toContain("Limiting who can read cards needs the configure permission");
    expect(getReading).not.toHaveBeenCalled();
  });
});
