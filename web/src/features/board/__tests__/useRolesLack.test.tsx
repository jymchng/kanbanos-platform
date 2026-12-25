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

const tenant = (role: string) => ({ resource_type: "tenant", role_keys: [role] });
const scoped = (resource_type: string, resource_id: string, workspace_id: string) => ({
  resource_type,
  resource_id,
  workspace_id,
  role_keys: ["workspace_admin"],
});

function run() {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  const wrapper = ({ children }: { children: ReactNode }) => (
    <QueryClientProvider client={client}>{children}</QueryClientProvider>
  );
  return { client, ...renderHook(() => useRolesLack("archive", "w1", "b1"), { wrapper }) };
}

const settled = (client: QueryClient) => waitFor(() => expect(client.isFetching()).toBe(0));

describe("useRolesLack", () => {
  beforeEach(() => {
    listRoles.mockReset().mockResolvedValue(roles);
  });

  it("reports a member, whose role has no archive permission", async () => {
    getMe.mockResolvedValue({ memberships: [tenant("member")] });
    const { result } = run();
    expect(result.current).toBe(false);
    await waitFor(() => expect(result.current).toBe(true));
  });

  it.each(["workspace_admin", "root"])("does not report %s", async (key) => {
    getMe.mockResolvedValue({ memberships: [tenant("member"), tenant(key)] });
    const { client, result } = run();
    await settled(client);
    expect(result.current).toBe(false);
  });

  it.each([
    ["workspace", "w2", "w2", true],
    ["board", "b2", "w1", true],
    ["hierarchy_node", "n9", "w2", true],
    ["workspace", "w1", "w1", false],
    ["board", "b1", "w1", false],
    ["hierarchy_node", "n1", "w1", false], // may cover the card: the server decides
  ])("archive role on %s %s in %s: reported = %s", async (type, id, workspace, reported) => {
    getMe.mockResolvedValue({ memberships: [tenant("member"), scoped(type, id, workspace)] });
    const { client, result } = run();
    await settled(client);
    await waitFor(() => expect(result.current).toBe(reported));
  });

  it("stays silent when the roles cannot be read", async () => {
    getMe.mockResolvedValue({ memberships: [tenant("member")] });
    listRoles.mockImplementation(async () => {
      throw new Error("offline");
    });
    const { client, result } = run();
    await settled(client);
    expect(result.current).toBe(false);
  });
});
