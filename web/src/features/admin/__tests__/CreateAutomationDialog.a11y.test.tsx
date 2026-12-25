import type { ReactNode } from "react";
import { fireEvent, render, screen, waitFor } from "@testing-library/react";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { describe, expect, it, vi } from "vitest";
import { CreateAutomationDialog } from "../AutomationsPage";

const mocks = vi.hoisted(() => ({
  post: vi.fn(),
  getRoutingRuleSchema: vi.fn(),
  getAutomationCatalog: vi.fn(),
}));

vi.mock("@/lib/api", async (importOriginal) => {
  const actual = await importOriginal<typeof import("@/lib/api")>();
  return {
    ...actual,
    getRoutingRuleSchema: mocks.getRoutingRuleSchema,
    getAutomationCatalog: mocks.getAutomationCatalog,
    api: { ...actual.api, post: mocks.post },
  };
});

const wrapper = ({ children }: { children: ReactNode }) => (
  <QueryClientProvider client={new QueryClient()}>{children}</QueryClientProvider>
);

describe("CreateAutomationDialog validation accessibility", () => {
  it("announces a rejected rule and moves focus to the first empty field", async () => {
    mocks.getRoutingRuleSchema.mockResolvedValue({});
    mocks.getAutomationCatalog.mockResolvedValue({ triggers: [], actions: [] });
    mocks.post.mockRejectedValue(new Error("key already exists"));
    render(<CreateAutomationDialog onClose={vi.fn()} onCreated={vi.fn()} />, { wrapper });

    const submit = screen.getByRole("button", { name: "Create" });
    await waitFor(() => expect((submit as HTMLButtonElement).disabled).toBe(false));
    submit.focus();
    expect(document.activeElement).toBe(submit);
    fireEvent.click(submit);

    const alert = await screen.findByRole("alert");
    await waitFor(() => expect(alert.textContent).toContain("Key, name and trigger type are required"));
    const key = screen.getByPlaceholderText("stale_bug_escalation");
    expect(key.getAttribute("aria-invalid")).toBe("true");
    expect(key.getAttribute("aria-describedby")).toBe(alert.id);
    expect(document.activeElement).toBe(key);

    // With the key filled, the next rejection puts focus on the name.
    fireEvent.change(key, { target: { value: "stale_bug" } });
    submit.focus();
    expect(document.activeElement).toBe(submit);
    fireEvent.click(submit);
    await waitFor(() => expect(document.activeElement).toBe(screen.getByLabelText("Name")));
    expect(screen.getByLabelText("Name").getAttribute("aria-describedby")).toBe(alert.id);
  });
});
