import { useQuery } from "@tanstack/react-query";
import { getMe, listRoles } from "@/lib/api";
import { grants, mayCoverCardsOf } from "./membershipScope";

/**
 * True once it is known that no role the signed-in identity holds where it could
 * count for this board's cards grants the permission. Policy rules can still
 * grant it per card, so use this to explain an action, not to block it: the
 * server decides. Unknown (loading or failed) reads as false. Shares its
 * queries with useCanCreateBoard.
 */
export function useRolesLack(permission: string, workspaceId: string, boardId: string): boolean {
  const { data: me } = useQuery({
    queryKey: ["me"],
    queryFn: ({ signal }) => getMe(signal),
    staleTime: 60_000,
  });
  const { data: roles } = useQuery({
    queryKey: ["roles"],
    queryFn: ({ signal }) => listRoles(signal),
    staleTime: 60_000,
  });
  if (!me?.memberships || !roles) return false;
  const memberships = me.memberships.filter((m) => mayCoverCardsOf(m, workspaceId, boardId));
  return !grants(memberships, roles, permission);
}
