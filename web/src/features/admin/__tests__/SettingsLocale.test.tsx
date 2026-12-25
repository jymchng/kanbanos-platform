import { fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { api, ApiError } from "@/lib/api";
import { setLocale } from "@/lib/locale";
import SettingsPage from "../SettingsPage";

vi.mock("@/lib/api", async (importActual) => ({
  ...(await importActual<typeof import("@/lib/api")>()),
  api: { get: vi.fn(), put: vi.fn(), post: vi.fn(), del: vi.fn() },
  getMe: async () => ({ identity: { id: "u1", tenant_id: "t1" }, memberships: [] }),
  listIdentities: async () => [],
  listMemberships: async () => [],
  revokeMembership: vi.fn(),
}));

// What the server stores: GET returns it, PUT replaces its config, unless the
// save is based on an old version.
let stored: { id: string; name: string; slug: string; version: number; config: Record<string, unknown> };

beforeEach(() => {
  setLocale("en-US");
  stored = {
    id: "t1",
    name: "Acme",
    slug: "acme",
    version: 1,
    config: { terminology: { task: "Task" }, locale: "en-US", timezone: "UTC", features: { beta: true } },
  };
  vi.mocked(api.get).mockImplementation(async () => ({ data: structuredClone(stored) }));
  vi.mocked(api.put).mockReset().mockImplementation(async (_path, body) => {
    const { expected_version: expected, ...fields } = body as typeof stored & { expected_version: number };
    if (expected !== stored.version) {
      throw new ApiError("tenant was modified concurrently", "concurrency_conflict", 409, {
        expected_version: expected,
        current_version: stored.version,
      });
    }
    stored = { ...stored, ...fields, version: stored.version + 1 };
    return { data: structuredClone(stored) };
  });
});
afterEach(() => setLocale(null));

const renderPage = () =>
  render(<QueryClientProvider client={new QueryClient()}><SettingsPage /></QueryClientProvider>);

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

/** Another admin saves after this page was opened. */
function saveAsSomeoneElse() {
  stored = {
    ...stored,
    version: stored.version + 1,
    name: "Acme Corp",
    config: { ...stored.config, terminology: { task: "Ticket" }, timezone: "Europe/Berlin", locale: "fr-FR" },
  };
}

const rowTexts = () =>
  within(screen.getByRole("dialog"))
    .getAllByRole("row")
    .slice(1)
    .map((row) => [...row.children].map((cell) => cell.textContent));

it("asks before saving over someone else's settings and then keeps both", async () => {
  renderPage();
  const locale = (await screen.findByLabelText("Locale")) as HTMLInputElement;
  const board = screen.getByLabelText("board") as HTMLInputElement;
  saveAsSomeoneElse();

  fireEvent.change(board, { target: { value: "Pipeline" } });
  fireEvent.change(locale, { target: { value: "de-DE" } });
  fireEvent.click(screen.getByRole("button", { name: "Save terminology" }));
  await screen.findByRole("dialog", { name: "Someone else changed this tenant" });
  expect(rowTexts()).toEqual([
    ["Name", "Acme", "Acme Corp", "Stays as it is now"],
    ["Label for task", "Task", "Ticket", "Stays as it is now"],
    ["Locale", "en-US", "fr-FR", "Stays as it is now"],
    ["Timezone", "UTC", "Europe/Berlin", "Stays as it is now"],
  ]);
  expect(stored.config.terminology).toEqual({ task: "Ticket" });
  expect([board.value, locale.value]).toEqual(["Pipeline", "de-DE"]);

  // Closing the dialog keeps the input and does not make the next save pass.
  fireEvent.click(screen.getByRole("button", { name: "Keep editing" }));
  expect([board.value, locale.value]).toEqual(["Pipeline", "de-DE"]);
  fireEvent.click(screen.getByRole("button", { name: "Save terminology" }));
  fireEvent.click(await screen.findByRole("button", { name: "Save again with my changes" }));
  await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
  expect(stored.name).toBe("Acme Corp");
  expect(stored.config).toEqual({
    terminology: { task: "Ticket", board: "Pipeline" },
    timezone: "Europe/Berlin",
    locale: "fr-FR",
    features: { beta: true },
  });

  // The page now shows the other admin's label and keeps the unsaved locale.
  expect((screen.getByLabelText("task") as HTMLInputElement).value).toBe("Ticket");
  expect(locale.value).toBe("de-DE");
  fireEvent.click(screen.getByRole("button", { name: "Save locale" }));
  await waitFor(() => expect(stored.config).toMatchObject({ terminology: { task: "Ticket", board: "Pipeline" }, locale: "de-DE" }));
});

it("shows which of their settings mine would replace, and can load theirs", async () => {
  renderPage();
  const locale = (await screen.findByLabelText("Locale")) as HTMLInputElement;
  saveAsSomeoneElse();

  fireEvent.change(locale, { target: { value: "de-DE" } });
  fireEvent.click(screen.getByRole("button", { name: "Save locale" }));
  await screen.findByRole("dialog");
  expect(rowTexts()).toContainEqual(["Locale", "en-US", "fr-FR", "de-DE"]);

  const saves = vi.mocked(api.put).mock.calls.length;
  fireEvent.click(screen.getByRole("button", { name: "Discard my changes and load theirs" }));
  expect(screen.queryByRole("dialog")).toBeNull();
  expect(locale.value).toBe("fr-FR");
  expect((screen.getByLabelText("task") as HTMLInputElement).value).toBe("Ticket");
  expect(api.put).toHaveBeenCalledTimes(saves);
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
