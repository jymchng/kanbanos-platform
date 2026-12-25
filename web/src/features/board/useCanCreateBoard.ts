import { useMemo } from "react";
import { useQuery } from "@tanstack/react-query";
import { getMe, listRoles } from "@/lib/api";
import { grants, inWorkspace } from "./membershipScope";

/**
 * Whether the signed-in identity may create boards in the given workspace.
 *
 * The answer is derived from data the API returns, never from a baked-in
 * username: we read the caller's memberships from GET /me, resolve the role
 * keys attached to them via GET /roles, and require the board-configuration
 * permission ("configure") that the backend policy check enforces for
 * POST /boards. As there, a role counts only when its own membership is
 * tenant-wide or inside this workspace.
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
    const memberships = (meQuery.data?.memberships ?? []).filter((m) => inWorkspace(m, workspaceId));
    return grants(memberships, rolesQuery.data ?? [], "configure");
  }, [meQuery.data, rolesQuery.data, workspaceId]);

  return { canCreate, loading: meQuery.isLoading || rolesQuery.isLoading };
}
