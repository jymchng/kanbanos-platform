import type { ReactNode } from "react";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { renderHook, waitFor } from "@testing-library/react";
import { beforeEach, describe, expect, it, vi } from "vitest";
import { useCanCreateBoard } from "../useCanCreateBoard";

const { getMe, listRoles } = vi.hoisted(() => ({ getMe: vi.fn(), listRoles: vi.fn() }));
vi.mock("@/lib/api", () => ({ getMe, listRoles }));

const viewer = { resource_type: "tenant", role_keys: ["viewer"] };
const admin = (resource_type: string, resource_id: string | null, workspace_id: string | null) => ({
  resource_type,
  resource_id,
  workspace_id,
  role_keys: ["workspace_admin"],
});

async function canCreateInW1(memberships: unknown[]) {
  getMe.mockResolvedValue({ memberships });
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  const wrapper = ({ children }: { children: ReactNode }) => (
    <QueryClientProvider client={client}>{children}</QueryClientProvider>
  );
  const { result } = renderHook(() => useCanCreateBoard("w1"), { wrapper });
  await waitFor(() => expect(result.current.loading).toBe(false));
  return result.current.canCreate;
}

// The same cases as TestBoardCreationHintMatchesTheServer (tests/integration).
describe("useCanCreateBoard", () => {
  beforeEach(() => {
    listRoles.mockReset().mockResolvedValue([
      { key: "viewer", permissions: ["view"] },
      { key: "workspace_admin", permissions: ["view", "configure"] },
    ]);
  });

  it.each([
    ["tenant-wide", admin("tenant", null, null), true],
    ["on this workspace", admin("workspace", "w1", "w1"), true],
    ["on a node of this workspace", admin("hierarchy_node", "n1", "w1"), true],
    ["on a board of this workspace", admin("board", "b1", "w1"), true],
    ["on another workspace", admin("workspace", "w2", "w2"), false],
    ["on a node of another workspace", admin("hierarchy_node", "n2", "w2"), false],
    ["on a board of another workspace", admin("board", "b2", "w2"), false],
    ["on a node that no longer exists", admin("hierarchy_node", "gone", null), false],
  ])("configure role %s, viewer tenant-wide", async (_name, membership, want) => {
    expect(await canCreateInW1([viewer, membership])).toBe(want);
  });

  it("is off for a tenant-wide viewer", async () => {
    expect(await canCreateInW1([viewer])).toBe(false);
  });
});
