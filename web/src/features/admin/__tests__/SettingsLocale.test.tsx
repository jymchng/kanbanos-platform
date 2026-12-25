import { fireEvent, render, screen, waitFor } from "@testing-library/react";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { api } from "@/lib/api";
import { setLocale } from "@/lib/locale";
import SettingsPage from "../SettingsPage";

vi.mock("@/lib/api", () => ({
  api: { get: vi.fn(), put: vi.fn(), post: vi.fn(), del: vi.fn() },
  getMe: async () => ({ identity: { id: "u1", tenant_id: "t1" }, memberships: [] }),
  listIdentities: async () => [],
  listMemberships: async () => [],
  revokeMembership: vi.fn(),
}));

beforeEach(() => {
  setLocale("en-US");
  vi.mocked(api.get).mockResolvedValue({
    data: {
      id: "t1",
      name: "Acme",
      slug: "acme",
      config: { terminology: { task: "Task" }, locale: "en-US", timezone: "UTC" },
    },
  } as never);
  vi.mocked(api.put).mockReset().mockResolvedValue({} as never);
});
afterEach(() => setLocale(null));

const sample = () => screen.getByTestId("locale-sample").textContent ?? "";

it("applies a saved locale without a reload and keeps the rest of the config", async () => {
  render(<SettingsPage />);
  const input = await screen.findByLabelText("Locale");
  expect(sample()).toContain("1,234,567.89");

  fireEvent.change(input, { target: { value: "de-DE" } });
  expect(sample()).toContain("1,234,567.89");
  fireEvent.click(screen.getByRole("button", { name: "Save locale" }));
  await waitFor(() => expect(sample()).toContain("1.234.567,89"));

  // The next save must not put the old locale back.
  fireEvent.click(screen.getByRole("button", { name: "Save terminology" }));
  await waitFor(() => expect(api.put).toHaveBeenCalledTimes(2));
  expect(vi.mocked(api.put).mock.calls[1]).toEqual([
    "/tenants/t1",
    expect.objectContaining({ config: { terminology: { task: "Task" }, locale: "de-DE", timezone: "UTC" } }),
  ]);
});

it("refuses an invalid locale and leaves the display alone when saving fails", async () => {
  render(<SettingsPage />);
  const input = await screen.findByLabelText("Locale");
  const save = screen.getByRole("button", { name: "Save locale" }) as HTMLButtonElement;

  fireEvent.change(input, { target: { value: "en_US" } });
  expect(save.disabled).toBe(true);
  expect(input.getAttribute("aria-invalid")).toBe("true");

  vi.mocked(api.put).mockRejectedValue(new Error("forbidden"));
  fireEvent.change(input, { target: { value: "de-DE" } });
  fireEvent.click(save);
  expect(await screen.findByText("forbidden")).toBeTruthy();
  expect(sample()).toContain("1,234,567.89");
});
