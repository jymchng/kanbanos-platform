import { useQuery } from "@tanstack/react-query";
import { getMe, listRoles } from "@/lib/api";

/**
 * True once it is known that none of the signed-in identity's roles grants the
 * permission. Policy rules can still grant it per card, so use this to explain
 * an action, not to block it: the server decides. Unknown (loading or failed)
 * reads as false. Shares its queries with useCanCreateBoard.
 */
export function useRolesLack(permission: string): boolean {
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
  const held = new Set(me.memberships.flatMap((m) => m.role_keys ?? []));
  return !roles.some(
    (role) =>
      held.has(role.key) && (role.permissions ?? []).some((granted) => granted === permission || granted === "*"),
  );
}
