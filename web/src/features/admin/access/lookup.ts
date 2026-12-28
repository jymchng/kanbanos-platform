import { useQuery } from "@tanstack/react-query";
import {
  ApiError,
  getBoard,
  getHierarchyAncestors,
  getHierarchyNode,
  getIdentity,
  getWorkspace,
  listIdentitiesByIds,
  listWorkspacesUpTo,
  searchBoards,
  searchHierarchy,
  searchIdentities,
  type Workspace,
} from "@/lib/api";

export type LookupKind = "workspace" | "hierarchy_node" | "board" | "person";

export const KIND_WORDS: Record<LookupKind, { one: string; many: string }> = {
  workspace: { one: "workspace", many: "workspaces" },
  hierarchy_node: { one: "node", many: "nodes" },
  board: { one: "board", many: "boards" },
  person: { one: "person or agent", many: "people or agents" },
};

/** Something with an id, by the name people know it by. */
export interface Named {
  id: string;
  name: string;
  /** Names above it, from the workspace down; for a person, the username. */
  path: string[];
  archived?: boolean;
  workspaceId?: string;
}

const RESULTS = 20;
const WORKSPACES = 200;
const ID = /^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/i;

export const isId = (text: string) => ID.test(text.trim());

export const pathText = (path: string[]) => path.join(" › ");

const person = (i: { id: string; display_name: string; username?: string }): Named => ({
  id: i.id,
  name: i.display_name || i.username || i.id,
  path: i.username ? [`@${i.username}`] : [],
});

/** The thing with this id, or null when there is none. */
async function find(kind: LookupKind, id: string, signal?: AbortSignal): Promise<Named | null> {
  try {
    if (kind === "person") return person(await getIdentity(id, signal));
    if (kind === "workspace") {
      const workspace = await getWorkspace(id, signal);
      return { id, name: workspace.name, path: [], archived: workspace.status === "archived", workspaceId: id };
    }
    const found = kind === "board" ? await getBoard(id, signal) : await getHierarchyNode(id, signal);
    const [workspace, above] = await Promise.all([
      getWorkspace(found.workspace_id, signal),
      kind === "board" ? [] : getHierarchyAncestors(id),
    ]);
    return {
      id,
      name: found.name,
      // Old data can have a parent in another workspace; the lists leave it out too.
      path: [workspace.name, ...above.filter((node) => node.workspace_id === found.workspace_id).map((node) => node.name)],
      archived: !!found.archived_at,
      workspaceId: found.workspace_id,
    };
  } catch (e) {
    if (e instanceof ApiError && e.status === 404) return null;
    throw e;
  }
}

async function search(
  kind: LookupKind,
  term: string,
  workspaces: Workspace[],
  signal?: AbortSignal,
): Promise<{ items: Named[]; more: boolean }> {
  if (isId(term)) {
    const found = await find(kind, term.trim(), signal);
    return { items: found ? [found] : [], more: false };
  }
  if (kind === "person") {
    const page = await searchIdentities({ q: term || undefined, limit: RESULTS }, signal);
    return { items: page.items.map(person), more: page.hasMore };
  }
  if (kind === "workspace") {
    const wanted = term.toLowerCase();
    const matches = workspaces.filter((w) => w.name.toLowerCase().includes(wanted));
    return {
      items: matches.slice(0, RESULTS).map((w) => ({ id: w.id, name: w.name, path: [], workspaceId: w.id })),
      more: matches.length > RESULTS || workspaces.length === WORKSPACES,
    };
  }
  const in_ = (id: string) => workspaces.find((w) => w.id === id)?.name ?? "";
  if (kind === "board") {
    const page = await searchBoards(term, RESULTS, signal);
    return {
      items: page.map((b) => ({ id: b.id, name: b.name, path: [in_(b.workspace_id)].filter(Boolean), workspaceId: b.workspace_id })),
      more: page.total > page.length,
    };
  }
  const page = await searchHierarchy(undefined, term, { limit: RESULTS }, signal);
  return {
    items: page.map((n) => ({
      id: n.id,
      name: n.name,
      path: [in_(n.workspace_id), ...(n.path_names ?? [])].filter(Boolean),
      workspaceId: n.workspace_id,
    })),
    more: page.total > page.length,
  };
}

export function useLookup(kind: LookupKind, term: string, enabled: boolean) {
  const needsWorkspaces = enabled && kind !== "person";
  const workspaces = useQuery({
    queryKey: ["workspaces", "lookup"],
    queryFn: ({ signal }) => listWorkspacesUpTo(WORKSPACES, signal),
    staleTime: 60_000,
    enabled: needsWorkspaces,
  });
  // Without the workspaces, nodes and boards are still found, by name only.
  const ready = !needsWorkspaces || workspaces.isSuccess || (workspaces.isError && kind !== "workspace");
  const matches = useQuery({
    queryKey: ["lookup", kind, term],
    queryFn: ({ signal }) => search(kind, term, workspaces.data ?? [], signal),
    staleTime: 30_000,
    enabled: enabled && ready,
  });
  const failed = matches.isError || (kind === "workspace" && workspaces.isError);
  return {
    items: matches.data?.items ?? [],
    more: matches.data?.more ?? false,
    pending: !failed && matches.isPending,
    failed,
    retry: () => void (matches.isError ? matches : workspaces).refetch(),
  };
}

/** Names for ids that are already chosen, by id; missing while unknown. */
export function useNames(kind: LookupKind, ids: string[]): Map<string, Named> {
  const known = [...new Set(ids.filter(isId))].sort();
  const names = useQuery({
    queryKey: ["names", kind, known],
    queryFn: async ({ signal }) => {
      if (kind === "person") return (await listIdentitiesByIds(known, signal)).map(person);
      const found = await Promise.all(known.map((id) => find(kind, id, signal)));
      return found.filter((item) => item !== null);
    },
    staleTime: 60_000,
    enabled: known.length > 0,
    placeholderData: (previous) => previous,
  });
  return new Map((names.data ?? []).map((item) => [item.id, item]));
}
