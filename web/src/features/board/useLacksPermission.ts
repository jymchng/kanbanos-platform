import { useQuery } from "@tanstack/react-query";
import { getMe, listPolicyRules, listRoles, type Membership } from "@/lib/api";
import { grants, mayBeAllowedByRule } from "./membershipScope";

/**
 * Whether the server is known to refuse the signed-in identity the permission
 * on a kind of resource: no role held through a membership that `covers` it
 * grants the permission, and no policy rule could. When something cannot be
 * loaded, `lacks` stays false, so that the page offers the action and the
 * server decides. The rules are only read when the roles do not settle it.
 */
export function useLacksPermission(
  permission: string,
  resourceType: string,
  covers: (membership: Membership) => boolean,
): { lacks: boolean; loading: boolean } {
  const me = useQuery({ queryKey: ["me"], queryFn: ({ signal }) => getMe(signal), staleTime: 60_000 });
  const roles = useQuery({ queryKey: ["roles"], queryFn: ({ signal }) => listRoles(signal), staleTime: 60_000 });
  const memberships = me.data?.memberships;
  const noRole = !!memberships && !!roles.data && !grants(memberships.filter(covers), roles.data, permission);
  const rules = useQuery({
    queryKey: ["policy-rules"],
    queryFn: ({ signal }) => listPolicyRules(signal),
    staleTime: 60_000,
    enabled: noRole,
  });
  const allRulesKnown = !!rules.data && !(rules.data.total > rules.data.length);
  return {
    lacks: noRole && allRulesKnown && !mayBeAllowedByRule(rules.data, permission, resourceType),
    loading: me.isLoading || roles.isLoading || rules.isLoading,
  };
}
