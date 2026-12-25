import type { HierarchyNode, Role } from "@/lib/api";
import { formatNumber } from "@/lib/format";
import { pathText, type Named } from "./lookup";

export type ScopeKind = "tenant" | "workspace" | "hierarchy_node" | "board";

export const SCOPE_WORDS: Record<string, string> = {
  tenant: "Whole tenant",
  workspace: "Workspace",
  hierarchy_node: "Node",
  board: "Board",
};

/** What each permission lets a person do. One that is not here is shown by its key. */
const DOES: Record<string, string> = {
  view: "see",
  create: "create",
  edit: "edit",
  delete: "delete",
  archive: "archive",
  restore: "restore",
  assign: "assign",
  move: "move",
  comment: "comment",
  attach: "attach files",
  transition: "change status",
  configure: "change settings",
  manage_permissions: "manage users and access",
  execute_automation: "run automations",
  delegate: "delegate work",
  approve: "approve",
  execute: "run agent work",
  claim: "claim cards",
};

function inList(words: string[]): string {
  return words.length < 2 ? words.join("") : `${words.slice(0, -1).join(", ")} and ${words[words.length - 1]}`;
}

export function permissionsOf(roles: Pick<Role, "key" | "permissions">[], keys: Iterable<string>): Set<string> {
  const wanted = new Set(keys);
  const held = new Set(roles.filter((r) => wanted.has(r.key)).flatMap((r) => r.permissions ?? []));
  return held.has("*") ? new Set([...held, ...Object.keys(DOES)]) : held;
}

/** What the roles allow, in words. Managing access only ever counts for the whole tenant. */
export function abilities(permissions: Set<string>, scope: ScopeKind): string {
  const known = Object.keys(DOES).filter((p) => permissions.has(p));
  const others = [...permissions].filter((p) => !(p in DOES) && p !== "*");
  return inList([
    ...known.filter((p) => scope === "tenant" || p !== "manage_permissions").map((p) => DOES[p]),
    ...others,
  ]);
}

const SHOWN_NODES = 5;

/**
 * Where the roles will count, following docs/api/authorization.md. `below` is
 * undefined while the nodes below are not known.
 */
export function placeInWords(scope: ScopeKind, place: Named | null, below?: HierarchyNode[]): string {
  if (scope === "tenant") return "everywhere in the tenant: in every workspace and on every node and board";
  if (!place) return "";
  const where = place.path.length > 0 ? `${place.name} (${pathText(place.path)})` : place.name;
  if (scope === "board") return `on the board ${where} and its cards, and nowhere else`;
  if (scope === "workspace") {
    return (
      `in the workspace ${where}, for what is on no board or node. ` +
      "A card on a board or node needs access to that board or node, or to the whole tenant, as well"
    );
  }
  if (!below) return `on the node ${where} and on every node below it`;
  if (below.length === 0) return `on the node ${where}. No node is below it now; one added later is included`;
  const names = below.slice(0, SHOWN_NODES).map((node) => node.name);
  if (below.length > SHOWN_NODES) names.push(`${formatNumber(below.length - SHOWN_NODES)} more`);
  return (
    `on the node ${where} and the ${below.length === 1 ? "node" : `${below.length >= 1000 ? "at least " : ""}${formatNumber(below.length)} nodes`} below it: ${inList(names)}. ` +
    "Nodes added there later are included"
  );
}
