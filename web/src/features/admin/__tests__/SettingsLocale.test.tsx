import { fireEvent, render, screen, waitFor } from "@testing-library/react";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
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

const renderPage = () =>
  render(
    <QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}>
      <SettingsPage />
    </QueryClientProvider>,
  );

// What the server stores: GET returns it, PUT replaces its config.
let stored: { id: string; name: string; slug: string; config: Record<string, unknown> };

beforeEach(() => {
  setLocale("en-US");
  stored = {
    id: "t1",
    name: "Acme",
    slug: "acme",
    config: { terminology: { task: "Task" }, locale: "en-US", timezone: "UTC", features: { beta: true } },
  };
  vi.mocked(api.get).mockImplementation(async () => ({ data: structuredClone(stored) }));
  vi.mocked(api.put).mockReset().mockImplementation(async (_path, body) => {
    stored = { ...stored, ...(body as typeof stored) };
    return {};
  });
});
afterEach(() => setLocale(null));

const sample = () => screen.getByTestId("locale-sample").textContent ?? "";

it("applies a saved locale without a reload and keeps the rest of the config", async () => {
  renderPage();
  const input = await screen.findByLabelText("Locale");
  expect(sample()).toContain("1,234,567.89");

  fireEvent.change(input, { target: { value: "de-DE" } });
  expect(sample()).toContain("1,234,567.89");
  fireEvent.click(screen.getByRole("button", { name: "Save locale" }));
  await waitFor(() => expect(sample()).toContain("1.234.567,89"));

  // The next save must not put the old locale back.
  fireEvent.click(screen.getByRole("button", { name: "Save terminology" }));
  await waitFor(() => expect(api.put).toHaveBeenCalledTimes(2));
  expect(stored.config).toEqual({
    terminology: { task: "Task" }, locale: "de-DE", timezone: "UTC", features: { beta: true },
  });
});

it("saves only the edited keys over what someone else saved meanwhile", async () => {
  renderPage();
  const locale = (await screen.findByLabelText("Locale")) as HTMLInputElement;
  const board = screen.getByLabelText("board") as HTMLInputElement;

  // Another admin changes other settings after this page was opened.
  stored.name = "Acme Corp";
  stored.config = { ...stored.config, terminology: { task: "Ticket" }, timezone: "Europe/Berlin", locale: "fr-FR" };

  fireEvent.change(board, { target: { value: "Pipeline" } });
  fireEvent.change(locale, { target: { value: "de-DE" } });
  fireEvent.click(screen.getByRole("button", { name: "Save terminology" }));
  await waitFor(() => expect(api.put).toHaveBeenCalledTimes(1));
  expect(stored.name).toBe("Acme Corp");
  expect(stored.config).toEqual({
    terminology: { task: "Ticket", board: "Pipeline" },
    timezone: "Europe/Berlin",
    locale: "fr-FR",
    features: { beta: true },
  });

  // The page now shows the other admin's label and keeps the unsaved locale.
  await waitFor(() => expect((screen.getByLabelText("task") as HTMLInputElement).value).toBe("Ticket"));
  expect(locale.value).toBe("de-DE");
  fireEvent.click(screen.getByRole("button", { name: "Save locale" }));
  await waitFor(() => expect(api.put).toHaveBeenCalledTimes(2));
  expect(stored.config).toMatchObject({ terminology: { task: "Ticket", board: "Pipeline" }, locale: "de-DE" });
});

it("refuses an invalid locale and leaves the display alone when saving fails", async () => {
  renderPage();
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
