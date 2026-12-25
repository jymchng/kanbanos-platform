import { act, render, screen } from "@testing-library/react";
import { memo } from "react";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { getTenant } from "./api";
import { formatNumber } from "./format";
import { getLocale, setLocale } from "./locale";
import { loadTenantLocale, useTenantLocaleSync } from "./tenantLocale";

vi.mock("./api", () => ({
  getTenant: vi.fn(),
  getToken: () => "token",
  getSessionIdentity: () => ({ tenant_id: "t1" }),
}));

const Page = memo(function Page() {
  return <p>{formatNumber(1234.5)}</p>;
});

function Shell() {
  return <Page key={useTenantLocaleSync()} />;
}

beforeEach(() => setLocale("en-US"));
afterEach(() => {
  setLocale(null);
  vi.mocked(getTenant).mockReset();
});

it("repaints memoized content when the tenant's locale differs from the cached one", async () => {
  vi.mocked(getTenant).mockResolvedValue({ id: "t1", config: { locale: "de-DE" } });
  render(<Shell />);
  expect(screen.getByText("1,234.5")).toBeTruthy();
  expect(await screen.findByText("1.234,5")).toBeTruthy();
  expect(window.localStorage.getItem("kanbanos_locale")).toBe("de-DE");
});

it("keeps the cached locale when the tenant cannot be read", async () => {
  vi.mocked(getTenant).mockRejectedValue(new Error("offline"));
  render(<Shell />);
  await act(async () => {});
  expect(screen.getByText("1,234.5")).toBeTruthy();
});

it("does not let a slow read overwrite a newer saved locale", async () => {
  let respond = (_: { id: string; config: { locale: string } }) => {};
  vi.mocked(getTenant).mockReturnValue(new Promise((resolve) => (respond = resolve)));
  const pending = loadTenantLocale("t1");
  setLocale("fr-FR");
  respond({ id: "t1", config: { locale: "de-DE" } });
  expect(await pending).toBe(false);
  expect(getLocale()).toBe("fr-FR");
});
