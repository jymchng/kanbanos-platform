import { useQuery } from "@tanstack/react-query";
import { getMe, type Membership } from "@/lib/api";
import { useLacksPermission } from "@/features/board/useLacksPermission";

const tenantWide = (membership: Membership) => membership.resource_type === "tenant";

/**
 * Whether to offer a tenant administration action, for which the server counts
 * only tenant-wide roles. `resourceType` is the one the server checks. True
 * until it is known that the server refuses.
 */
export function useMayAdminister(permission: "configure" | "manage_permissions", resourceType: string): boolean {
  return !useLacksPermission(permission, resourceType, tenantWide).lacks;
}

/**
 * Whether to ask the server for somebody's memberships or credentials, which
 * needs `manage_permissions` unless they are your own. Nothing should be
 * requested while `loading`.
 */
export function useMayRead(resourceType: "membership" | "credential", identityId: string) {
  const { lacks, loading } = useLacksPermission("manage_permissions", resourceType, tenantWide);
  const me = useQuery({ queryKey: ["me"], queryFn: ({ signal }) => getMe(signal), staleTime: 60_000 });
  const own = me.data?.identity?.id === identityId;
  return { own, mayManage: !lacks, mayRead: !loading && (own || !lacks), loading };
}

/** The line shown in place of actions the person cannot use. */
export function NeedsPermission({ action, permission }: { action: string; permission: string }) {
  return (
    <p className="text-sm text-slate-400">
      {action} needs the <span className="font-mono text-slate-300">{permission}</span> permission for the whole tenant.
    </p>
  );
}
