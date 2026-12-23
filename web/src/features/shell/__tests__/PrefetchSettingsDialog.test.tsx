import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { fireEvent, render, screen } from "@testing-library/react";
import { beforeEach, describe, expect, it } from "vitest";
import { readPrefetchSettings } from "@/lib/prefetchSettings";
import { PrefetchSettingsDialog } from "../PrefetchSettingsDialog";

function renderDialog() {
  const client = new QueryClient();
  return render(
    <QueryClientProvider client={client}>
      <PrefetchSettingsDialog open onClose={() => {}} />
    </QueryClientProvider>,
  );
}

beforeEach(() => window.localStorage.clear());

describe("PrefetchSettingsDialog", () => {
  it("shows the defaults", () => {
    renderDialog();
    expect(readPrefetchSettings()).toEqual({ enabled: true, budget: 20, idleWarmup: false });
    expect((screen.getByLabelText(/Prefetch on hover and focus/) as HTMLInputElement).checked).toBe(true);
    expect((screen.getByLabelText(/Warm likely next queries when idle/) as HTMLInputElement).checked).toBe(false);
    expect((screen.getByLabelText("Prefetch cache budget") as HTMLInputElement).value).toBe("20");
  });

  it("disables prefetching and the budget input", () => {
    renderDialog();
    fireEvent.click(screen.getByLabelText(/Prefetch on hover and focus/));

    expect(readPrefetchSettings().enabled).toBe(false);
    expect((screen.getByLabelText("Prefetch cache budget") as HTMLInputElement).disabled).toBe(true);
  });

  it("persists a clamped budget", () => {
    renderDialog();
    const input = screen.getByLabelText("Prefetch cache budget");
    fireEvent.change(input, { target: { value: "7" } });
    expect(readPrefetchSettings().budget).toBe(7);

    fireEvent.change(input, { target: { value: "500" } });
    expect(readPrefetchSettings().budget).toBe(100);
  });

  it("opts into idle warmup", () => {
    renderDialog();
    fireEvent.click(screen.getByLabelText(/Warm likely next queries when idle/));
    expect(readPrefetchSettings().idleWarmup).toBe(true);
  });

  it("renders dev telemetry", () => {
    renderDialog();
    const telemetry = screen.getByRole("region", { name: "Prefetch telemetry" });
    expect(telemetry.textContent).toContain("hits");
    expect(telemetry.textContent).toContain("misses");
    expect(telemetry.textContent).toContain("evictions");
    expect(telemetry.textContent).toContain("active keys");
  });
});
