import type { Membership } from "@/lib/api";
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

/** The line shown in place of actions the person cannot use. */
export function NeedsPermission({ action, permission }: { action: string; permission: string }) {
  return (
    <p className="text-sm text-slate-400">
      {action} needs the <span className="font-mono text-slate-300">{permission}</span> permission for the whole tenant.
    </p>
  );
}
