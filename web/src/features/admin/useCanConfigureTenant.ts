import { useQuery } from "@tanstack/react-query";
import { getMe, listRoles } from "@/lib/api";

/**
 * True once it is known that a tenant-wide role of the signed-in identity
 * grants `configure`, which the server requires for tenant administration. A
 * role held on a workspace, node or board does not count there. Shares its
 * queries with useCanCreateBoard.
 */
export function useCanConfigureTenant(): boolean {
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
  const held = new Set(
    (me?.memberships ?? []).filter((m) => m.resource_type === "tenant").flatMap((m) => m.role_keys ?? []),
  );
  return (roles ?? []).some(
    (role) => held.has(role.key) && (role.permissions ?? []).some((granted) => granted === "configure" || granted === "*"),
  );
}
