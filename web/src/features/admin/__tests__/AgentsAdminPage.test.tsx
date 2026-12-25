import { fireEvent, render, screen, waitFor } from "@testing-library/react";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import type { AgentProfile, Identity, Membership, Page } from "@/lib/api";
import AgentsAdminPage from "../AgentsAdminPage";

const mocks = vi.hoisted(() => ({
  listIdentities: vi.fn(),
  listAgents: vi.fn(),
  listMemberships: vi.fn(),
}));

vi.mock("@/lib/api", async (importOriginal) => {
  const actual = await importOriginal<typeof import("@/lib/api")>();
  return { ...actual, ...mocks };
});

const renderPage = () =>
  render(
    <QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}>
      <AgentsAdminPage />
    </QueryClientProvider>,
  );

function page<T>(items: T[]): Page<T> {
  return Object.assign(items, { total: items.length, items, limit: 500, offset: 0 });
}

function makeAgents(count: number): Identity[] {
  return Array.from({ length: count }, (_, index) => {
    const number = index + 1;
    return {
      id: `agent-${number}`,
      tenant_id: "tenant-1",
      type: "agent",
      username: `agent${number}`,
      display_name: `Agent ${number}`,
      status: "active",
      created_at: "2026-01-01T00:00:00Z",
      updated_at: "2026-01-01T00:00:00Z",
    };
  });
}

const options = () => screen.getAllByRole("option");

function scrollerOf(container: HTMLElement): HTMLElement {
  const node = container.querySelector<HTMLElement>('[class*="overflow-y-auto"]');
  if (!node) throw new Error("agent list scroll container not found");
  return node;
}

describe("AgentsAdminPage agent list", () => {
  beforeEach(() => {
    localStorage.clear();
    mocks.listIdentities.mockReset().mockResolvedValue(page(makeAgents(500)));
    mocks.listAgents.mockReset().mockResolvedValue(page<AgentProfile>([]));
    mocks.listMemberships.mockReset().mockResolvedValue(page<Membership>([]));
    // The page's role/capability catalogue goes through a raw fetch.
    vi.stubGlobal(
      "fetch",
      vi.fn(async () => ({ ok: true, json: async () => ({ data: [] }) })),
    );
  });

  afterEach(() => {
    vi.unstubAllGlobals();
  });

  it("virtualizes 500 agents with bounded DOM and ARIA metadata", async () => {
    const view = renderPage();
    await waitFor(() => expect(options().length).toBeGreaterThan(0));

    expect(options()[0].getAttribute("aria-setsize")).toBe("500");
    expect(options()[0].getAttribute("aria-posinset")).toBe("1");
    expect(options()[0].getAttribute("aria-selected")).toBe("true");
    expect(options().length).toBeLessThan(30);

    const scroller = scrollerOf(view.container);
    // Retry the scroll until the window moves: on the first frames the list's
    // active-row effect can still reset scrollTop, and under full-suite load
    // the ordering is not deterministic. Once the effect has run once, the
    // user scroll wins.
    await waitFor(
      () => {
        scroller.scrollTop = 56 * 200;
        fireEvent.scroll(scroller);
        expect(screen.getByRole("option", { name: /Agent 201/ })).toBeTruthy();
      },
      { timeout: 5000 },
    );

    const row201 = screen.getByRole("option", { name: /Agent 201/ });
    expect(row201.getAttribute("aria-posinset")).toBe("201");
    expect(row201.getAttribute("aria-setsize")).toBe("500");
    expect(options().length).toBeLessThan(30);

    // The active row stays mounted outside the window, and scrolling does not
    // move the selection away from it.
    expect(options().some((row) => row.getAttribute("aria-posinset") === "1")).toBe(true);
    expect(screen.getByRole("heading", { name: "Agent 1" })).toBeTruthy();

    // Back at the top, the original row is still the selected roving tab stop.
    scroller.scrollTop = 0;
    fireEvent.scroll(scroller);
    await waitFor(
      () =>
        expect(
          options().find((row) => row.getAttribute("aria-posinset") === "1")?.getAttribute("aria-selected"),
        ).toBe("true"),
      { timeout: 5000 },
    );
  });

  it("keeps the memberships table inside a horizontal scroll container", async () => {
    const membership: Membership = {
      id: "membership-1",
      tenant_id: "tenant-1",
      identity_id: "agent-1",
      resource_type: "tenant",
      resource_id: null,
      role_keys: ["tenant_admin"],
      created_at: "2026-01-01T00:00:00Z",
    };
    mocks.listMemberships.mockResolvedValue(page([membership]));
    const view = renderPage();
    const revoke = await screen.findByRole("button", { name: /^Revoke/ });

    const table = revoke.closest("table");
    expect(table).toBeTruthy();
    expect(table?.parentElement?.className).toContain("overflow-x-auto");
    // The action column has no visible header text but must not be empty.
    expect(screen.getByRole("columnheader", { name: "Actions" })).toBeTruthy();
    // The split layout must let both columns shrink below their content width.
    const grid = view.container.querySelector('[class*="lg:grid-cols-[minmax(260px"]');
    expect(grid).toBeTruthy();
    for (const child of Array.from(grid?.children ?? [])) {
      expect(child.className).toContain("min-w-0");
    }
  });

  it("lets the capability catalogue shrink under 200% text", async () => {
    vi.stubGlobal(
      "fetch",
      vi.fn(async (url: string) => ({
        ok: true,
        json: async () =>
          String(url).includes("/agent/capabilities")
            ? { data: [{ key: "backend-development", name: "Backend Development", description: "Implements services." }] }
            : { data: [] },
      })),
    );
    renderPage();

    const key = await screen.findByText("backend-development");
    expect(key.className).toContain("break-all");
    expect(key.closest('[class*="min-w-0"]')).toBeTruthy();
  });

  it("moves selection and roving focus with the keyboard", async () => {
    renderPage();
    await waitFor(() => expect(options().length).toBeGreaterThan(1));

    options()[0].focus();
    fireEvent.keyDown(options()[0], { key: "ArrowDown" });
    await waitFor(() => expect(document.activeElement).toBe(options()[1]));
    expect(options()[1].getAttribute("aria-selected")).toBe("true");
    expect(options()[1].getAttribute("tabindex")).toBe("0");
    expect(options()[0].getAttribute("tabindex")).toBe("-1");

    fireEvent.keyDown(document.activeElement as HTMLElement, { key: "End" });
    await waitFor(() => expect(document.activeElement?.getAttribute("aria-posinset")).toBe("500"));
    expect(document.activeElement?.getAttribute("aria-selected")).toBe("true");

    fireEvent.keyDown(document.activeElement as HTMLElement, { key: "Home" });
    await waitFor(() => expect(document.activeElement?.getAttribute("aria-posinset")).toBe("1"));
  });
});
