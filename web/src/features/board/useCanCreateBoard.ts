import { useMemo } from "react";
import { useQuery } from "@tanstack/react-query";
import { getMe, listRoles } from "@/lib/api";

/**
 * Whether the signed-in identity may create boards in the given workspace.
 *
 * The answer is derived from data the API returns, never from a baked-in
 * username: we read the caller's memberships from GET /me, resolve the role
 * keys attached to them via GET /roles, and require the board-configuration
 * permission ("configure") that the backend policy check enforces for
 * POST /boards. The membership must also cover the active workspace (tenant,
 * matching workspace, or hierarchy node scope).
 */
export function useCanCreateBoard(workspaceId: string | null): { canCreate: boolean; loading: boolean } {
  const meQuery = useQuery({
    queryKey: ["me"],
    queryFn: ({ signal }) => getMe(signal),
    staleTime: 60_000,
  });
  const rolesQuery = useQuery({
    queryKey: ["roles"],
    queryFn: ({ signal }) => listRoles(signal),
    staleTime: 60_000,
  });

  const canCreate = useMemo(() => {
    const memberships = meQuery.data?.memberships ?? [];
    const inScope = memberships.some(
      (m) =>
        m.resource_type === "tenant" ||
        m.resource_type === "hierarchy_node" ||
        (!!workspaceId &&
          (m.workspace_id === workspaceId || (m.resource_type === "workspace" && m.resource_id === workspaceId))),
    );
    if (!inScope) return false;
    const roleKeys = new Set(memberships.flatMap((m) => m.role_keys ?? []));
    const permissions = new Set(
      (rolesQuery.data ?? [])
        .filter((role) => roleKeys.has(role.key))
        .flatMap((role) => role.permissions ?? []),
    );
    return permissions.has("configure") || permissions.has("*");
  }, [meQuery.data, rolesQuery.data, workspaceId]);

  return { canCreate, loading: meQuery.isLoading || rolesQuery.isLoading };
}
