import type { Membership, PolicyRule } from "@/lib/api";

/**
 * Whether a membership's roles count for what is in a workspace but on no node
 * or board, such as a new board: tenant-wide, or any scope inside it. The
 * server reports the workspace a node or board membership lies in.
 */
export function inWorkspace(m: Membership, workspaceId: string | null): boolean {
  return m.resource_type === "tenant" || (!!workspaceId && m.workspace_id === workspaceId);
}

/**
 * Whether a membership's roles may count for a card on the board. A node
 * membership in the workspace may: which nodes it covers is not known here.
 */
export function mayCoverCardsOf(m: Membership, workspaceId: string, boardId: string): boolean {
  return inWorkspace(m, workspaceId) && (m.resource_type !== "board" || m.resource_id === boardId);
}

/** Whether a role held through one of the memberships grants the permission. */
export function grants(
  memberships: Membership[],
  roles: { key: string; permissions?: string[] }[],
  permission: string,
): boolean {
  const held = new Set(memberships.flatMap((m) => m.role_keys ?? []));
  return roles.some(
    (role) =>
      held.has(role.key) && (role.permissions ?? []).some((granted) => granted === permission || granted === "*"),
  );
}

/**
 * Whether a policy rule may allow the permission on the resource type without a
 * role. Its condition is not evaluated here, so this errs towards true.
 */
export function mayBeAllowedByRule(rules: PolicyRule[], permission: string, resourceType: string): boolean {
  return rules.some((rule) => {
    const actions = rule.actions ?? [];
    return (
      rule.effect === "allow" &&
      (!rule.resource_type || rule.resource_type === resourceType) &&
      (actions.length === 0 || actions.includes(permission) || actions.includes("*"))
    );
  });
}
