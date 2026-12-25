import type { ReactNode } from "react";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { renderHook, waitFor } from "@testing-library/react";
import { beforeEach, describe, expect, it, vi } from "vitest";
import { useRolesLack } from "../useRolesLack";

const { getMe, listRoles } = vi.hoisted(() => ({ getMe: vi.fn(), listRoles: vi.fn() }));
vi.mock("@/lib/api", () => ({ getMe, listRoles }));

const roles = [
  { key: "member", permissions: ["view", "edit"] },
  { key: "workspace_admin", permissions: ["view", "archive"] },
  { key: "root", permissions: ["*"] },
];

function run() {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  const wrapper = ({ children }: { children: ReactNode }) => (
    <QueryClientProvider client={client}>{children}</QueryClientProvider>
  );
  return { client, ...renderHook(() => useRolesLack("archive"), { wrapper }) };
}

const settled = (client: QueryClient) => waitFor(() => expect(client.isFetching()).toBe(0));

describe("useRolesLack", () => {
  beforeEach(() => {
    listRoles.mockReset().mockResolvedValue(roles);
  });

  it("reports a member, whose role has no archive permission", async () => {
    getMe.mockResolvedValue({ memberships: [{ role_keys: ["member"] }] });
    const { result } = run();
    expect(result.current).toBe(false);
    await waitFor(() => expect(result.current).toBe(true));
  });

  it.each(["workspace_admin", "root"])("does not report %s", async (key) => {
    getMe.mockResolvedValue({ memberships: [{ role_keys: ["member"] }, { role_keys: [key] }] });
    const { client, result } = run();
    await settled(client);
    expect(result.current).toBe(false);
  });

  it("stays silent when the roles cannot be read", async () => {
    getMe.mockResolvedValue({ memberships: [{ role_keys: ["member"] }] });
    listRoles.mockImplementation(async () => {
      throw new Error("offline");
    });
    const { client, result } = run();
    await settled(client);
    expect(result.current).toBe(false);
  });
});
