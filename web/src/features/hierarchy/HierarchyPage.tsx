/**
 * HierarchyPage — workspace hierarchy browser.
 *
 * Left pane: expandable node tree built client-side from the hierarchy
 * search endpoint (empty q lists every node of the workspace), with lazy
 * child refresh via listHierarchyChildren on first expand. Right pane:
 * selected node detail (ancestors breadcrumb, metadata JSON, descendants,
 * related entities) and node actions (create child, move, archive).
 *
 * lib/api usage: typed helpers where available (listWorkspaces,
 * searchHierarchy, listNodeTypes, listHierarchyChildren,
 * getHierarchyAncestors, getHierarchyDescendants). The scaffold client has
 * no generic `api` export, so endpoints without typed helpers (node
 * create/move/archive, entity-by-node listing) go through a local rawCall()
 * that mirrors the client conventions (bearer token from storage, /api/v1
 * base, {data} envelope unwrapping).
 */
import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import { useParams, useSearchParams } from "react-router-dom";
import {
  getHierarchyAncestors,
  getHierarchyDescendants,
  getToken,
  listHierarchyChildren,
  listNodeTypes,
  listWorkspaces,
  searchHierarchy,
} from "@/lib/api";
import type { EntityRecord, HierarchyNode, Workspace } from "@/lib/api";
import { Badge } from "@/components/ui/Badge";
import { Button } from "@/components/ui/Button";
import { Card } from "@/components/ui/Card";
import { Dialog } from "@/components/ui/Dialog";
import { EmptyState } from "@/components/ui/EmptyState";
import { Input } from "@/components/ui/Input";
import { Select } from "@/components/ui/Select";
import { Spinner } from "@/components/ui/Spinner";
import { Textarea } from "@/components/ui/Textarea";
import { formatDateTime, formatNumber } from "@/lib/format";

// ---------------------------------------------------------------- helpers

interface TypeSummary {
  key: string;
  label_singular: string;
  is_container: boolean;
  is_board: boolean;
  color?: string;
}

/** Raw REST call mirroring the scaffold client conventions (see file header). */
async function rawCall<T>(method: string, path: string, body?: unknown): Promise<T> {
  const headers: Record<string, string> = { "Content-Type": "application/json" };
  const token = getToken();
  if (token) headers.Authorization = `Bearer ${token}`;
  const res = await fetch(`/api/v1${path}`, {
    method,
    headers,
    ...(body === undefined ? {} : { body: JSON.stringify(body) }),
  });
  const payload = (await res.json().catch(() => null)) as
    | { data?: T & { error?: { message?: string } } }
    | null;
  // Errors are wrapped like any other payload: {data: {error: {...}}}.
  if (!res.ok) throw new Error(payload?.data?.error?.message ?? `Request failed (${res.status})`);
  return (payload !== null && payload.data !== undefined ? payload.data : payload) as T;
}

function errText(e: unknown): string {
  if (e instanceof Error) return e.message;
  if (e && typeof e === "object" && "message" in e) return String((e as { message: unknown }).message);
  return String(e);
}

function isArchived(node: HierarchyNode): boolean {
  return !!(node as { archived_at?: string | null }).archived_at;
}

function Field(props: { label: string; children: React.ReactNode; hint?: string }) {
  return (
    <label className="block text-sm">
      <span className="mb-1 block text-slate-300">{props.label}</span>
      {props.children}
      {props.hint ? <span className="mt-1 block text-xs text-slate-500">{props.hint}</span> : null}
    </label>
  );
}

function Banner({ kind, text, id }: { kind: "error" | "notice"; text: string; id?: string }) {
  return (
    <div
      id={id}
      role={kind === "error" ? "alert" : "status"}
      className={
        "mb-3 rounded border px-3 py-2 text-sm " +
        (kind === "error"
          ? "border-red-900 bg-red-950/60 text-red-200"
          : "border-emerald-900 bg-emerald-950/60 text-emerald-200")
      }
    >
      {text}
    </div>
  );
}

function DialogActions(props: {
  onClose: () => void;
  busy?: boolean;
  confirmLabel: string;
  confirmVariant?: "default" | "destructive";
  onConfirm: () => void;
}) {
  return (
    <div className="mt-4 flex justify-end gap-2 border-t border-slate-800 pt-3">
      <Button variant="outline" onClick={props.onClose}>Cancel</Button>
      <Button
        variant={props.confirmVariant ?? "default"}
        onClick={props.onConfirm}
        disabled={props.busy}
      >
        {props.confirmLabel}
      </Button>
    </div>
  );
}

// ---------------------------------------------------------------- page

export default function HierarchyPage() {
  const params = useParams();
  const [workspaces, setWorkspaces] = useState<Workspace[]>([]);
  const [workspaceId, setWorkspaceId] = useState(params.workspaceId ?? "");
  const [nodes, setNodes] = useState<Record<string, HierarchyNode>>({});
  const [childLoaded, setChildLoaded] = useState<Set<string>>(new Set());
  const [expanded, setExpanded] = useState<Set<string>>(new Set());
  const [typeIndex, setTypeIndex] = useState<Record<string, Record<string, TypeSummary>>>({});
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState<string | null>(null);
  const [notice, setNotice] = useState<string | null>(null);
  const [query, setQuery] = useState("");
  // A link can name the node to open.
  const linkedNode = useSearchParams()[0].get("node");
  const [selectedId, setSelectedId] = useState<string | null>(linkedNode);

  // dialogs
  const [createParent, setCreateParent] = useState<HierarchyNode | null>(null);
  const [moveTarget, setMoveTarget] = useState<HierarchyNode | null>(null);
  const [archiveNode, setArchiveNode] = useState<HierarchyNode | null>(null);

  const selected = selectedId ? nodes[selectedId] ?? null : null;

  // Load workspaces once; prefer the :workspaceId route param.
  useEffect(() => {
    let alive = true;
    (async () => {
      try {
        const page = await listWorkspaces();
        const list = page.items;
        if (!alive) return;
        setWorkspaces(list);
        setWorkspaceId((cur) => cur || list[0]?.id || "");
        if (list.length === 0) setLoading(false);
      } catch (e) {
        if (!alive) return;
        setError(errText(e));
        setLoading(false);
      }
    })();
    return () => {
      alive = false;
    };
  }, []);

  // Reloading the workspace on screen keeps the open branches, and the tree when
  // the reload fails.
  const shownWorkspace = useRef("");
  const loadWorkspace = useCallback(async (wsId: string) => {
    if (!wsId) return;
    const reload = shownWorkspace.current === wsId;
    setLoading(true);
    setError(null);
    try {
      const page = await searchHierarchy(wsId, "", { limit: 1000 });
      const items = page.items;
      const map: Record<string, HierarchyNode> = {};
      for (const n of items) map[n.id] = n;
      setNodes(map);
      setChildLoaded(new Set(items.map((n) => n.id)));
      const aboveLinked = linkedNode && !reload ? map[linkedNode]?.path.split("/").filter(Boolean) ?? [] : [];
      setExpanded(
        (cur) => new Set([...items.filter((n) => (reload ? cur.has(n.id) : n.depth === 0)).map((n) => n.id), ...aboveLinked]),
      );
      shownWorkspace.current = wsId;
      setSelectedId((cur) => (cur && map[cur] ? cur : items[0]?.id ?? null));
      // Node-type catalogues for every schema used in this workspace.
      const schemaIds = Array.from(new Set(items.map((n) => n.schema_id).filter(Boolean)));
      const next: Record<string, Record<string, TypeSummary>> = {};
      for (const sid of schemaIds) {
        try {
          const types = (await listNodeTypes(sid)).items;
          const byKey: Record<string, TypeSummary> = {};
          for (const t of types) {
            byKey[t.key] = {
              key: t.key,
              label_singular: t.label_singular || t.key,
              is_container: !!t.is_container,
              is_board: !!t.is_board,
              color: t.color,
            };
          }
          next[sid] = byKey;
        } catch {
          next[sid] = {};
        }
      }
      setTypeIndex((cur) => ({ ...cur, ...next }));
    } catch (e) {
      setError(errText(e));
      if (!reload) setNodes({});
    } finally {
      setLoading(false);
    }
  }, [linkedNode]);

  useEffect(() => {
    if (workspaceId) void loadWorkspace(workspaceId);
  }, [workspaceId, loadWorkspace]);

  // Derived structure: parent -> child ids, roots.
  const childrenOf = useMemo(() => {
    const m: Record<string, string[]> = {};
    const roots: string[] = [];
    for (const n of Object.values(nodes)) {
      if (n.depth === 0 || !n.parent_id) {
        roots.push(n.id);
        continue;
      }
      (m[n.parent_id] ??= []).push(n.id);
    }
    for (const k of Object.keys(m)) m[k].sort((a, b) => (nodes[a]?.position ?? 0) - (nodes[b]?.position ?? 0));
    roots.sort((a, b) => (nodes[a]?.position ?? 0) - (nodes[b]?.position ?? 0));
    return { m, roots };
  }, [nodes]);

  const typeLabel = useCallback(
    (n?: HierarchyNode): string => {
      if (!n) return "";
      const t = typeIndex[n.schema_id]?.[n.node_type_key];
      return t ? t.label_singular : n.node_type_key;
    },
    [typeIndex],
  );

  const toggle = useCallback(
    async (id: string) => {
      setExpanded((cur) => {
        const next = new Set(cur);
        if (next.has(id)) next.delete(id);
        else next.add(id);
        return next;
      });
      // Lazy refresh of children on first expand (keeps the tree current
      // after create/move/archive even if the snapshot is stale).
      if (!childLoaded.has(id)) {
        try {
          const kids = await listHierarchyChildren(id);
          setNodes((cur) => {
            const next = { ...cur };
            for (const k of kids) next[k.id] = k;
            return next;
          });
        } catch (e) {
          setError(errText(e));
        }
        setChildLoaded((cur) => new Set(cur).add(id));
      }
    },
    [childLoaded],
  );

  const filteredIds = useMemo(() => {
    const q = query.trim().toLowerCase();
    if (!q) return null;
    return Object.values(nodes)
      .filter((n) => n.name.toLowerCase().includes(q) || n.node_type_key.toLowerCase().includes(q))
      .map((n) => n.id);
  }, [nodes, query]);

  return (
    <div className="space-y-4 px-4 py-6 md:px-6">
      <div className="flex flex-wrap items-center gap-3 border-b border-slate-800 pb-2">
        <h1 className="text-sm font-bold uppercase tracking-[0.12em] text-slate-200">Hierarchy</h1>
        <div className="ml-auto flex w-full items-center gap-2 sm:w-auto">
          <span className="shrink-0 text-sm text-slate-400">Workspace</span>
          <Select
            aria-label="Workspace"
            className="min-w-0 flex-1 sm:w-56"
            value={workspaceId}
            onChange={(e) => setWorkspaceId(String(e.target.value))}
          >
            {workspaces.map((w) => (
              <option key={w.id} value={w.id}>
                {w.name}
              </option>
            ))}
          </Select>
        </div>
      </div>

      {error ? <Banner kind="error" text={error} /> : null}
      {notice ? <Banner kind="notice" text={notice} /> : null}

      <div className="grid grid-cols-1 gap-4 lg:grid-cols-[minmax(320px,2fr)_3fr]">
        {/* ------------------------------------------------ left: tree */}
        <Card className="p-3">
          <div className="mb-2 flex items-center gap-2">
            <Input
              aria-label="Filter hierarchy nodes"
              placeholder="Filter nodes..."
              value={query}
              onChange={(e) => setQuery(e.target.value)}
              className="flex-1"
            />
            {selected ? (
              <Button variant="ghost" size="sm" onClick={() => setCreateParent(selected)} title="Create child node">
                + Child
              </Button>
            ) : null}
          </div>
          <div className="max-h-[70vh] overflow-auto">
            {loading ? (
              <div className="flex items-center gap-2 p-3 text-slate-400">
                <Spinner label="" /> Loading hierarchy...
              </div>
            ) : filteredIds ? (
              filteredIds.length === 0 ? (
                <p className="p-3 text-sm text-slate-500">No nodes match the filter.</p>
              ) : (
                <ul className="space-y-0.5">
                  {filteredIds.map((id) => (
                    <FlatRow
                      key={id}
                      node={nodes[id]}
                      typeLabel={typeLabel(nodes[id])}
                      selected={id === selectedId}
                      onSelect={() => setSelectedId(id)}
                    />
                  ))}
                </ul>
              )
            ) : childrenOf.roots.length === 0 ? (
              <EmptyState
                title="No hierarchy nodes"
                description="Create a child node once a root exists, or seed the workspace hierarchy."
              />
            ) : (
              <ul className="space-y-0.5">
                {childrenOf.roots.map((id) => (
                  <NodeRow
                    key={id}
                    id={id}
                    depth={0}
                    nodes={nodes}
                    childrenOf={childrenOf.m}
                    expanded={expanded}
                    selectedId={selectedId}
                    typeLabel={typeLabel}
                    onToggle={toggle}
                    onSelect={setSelectedId}
                    onCreateChild={(n) => setCreateParent(n)}
                    onMove={(n) => setMoveTarget(n)}
                    onArchive={(n) => setArchiveNode(n)}
                  />
                ))}
              </ul>
            )}
          </div>
        </Card>

        {/* ------------------------------------------------ right: detail */}
        <NodeDetail
          node={selected}
          typeLabel={selected ? typeLabel(selected) : ""}
          onCreateChild={(n) => setCreateParent(n)}
          onMove={(n) => setMoveTarget(n)}
        />
      </div>

      {createParent ? (
        <CreateChildDialog
          parent={createParent}
          types={typeIndex[createParent.schema_id] ?? {}}
          onClose={() => setCreateParent(null)}
          onCreated={async (msg) => {
            setCreateParent(null);
            setNotice(msg);
            await loadWorkspace(createParent.workspace_id);
          }}
        />
      ) : null}

      {moveTarget ? (
        <MoveNodeDialog
          node={moveTarget}
          workspaceId={moveTarget.workspace_id}
          onClose={() => setMoveTarget(null)}
          onMoved={async (msg, parent) => {
            setMoveTarget(null);
            setNotice(msg);
            // Open the way to the new place.
            const branch = parent?.path.split("/") ?? [];
            setExpanded((cur) => new Set([...cur, ...branch]));
            await loadWorkspace(moveTarget.workspace_id);
          }}
        />
      ) : null}

      {archiveNode ? (
        <ConfirmDialog
          title="Archive node"
          body={`Archive "${archiveNode.name}"? The node can be restored later via POST /hierarchy-nodes/{id}/restore.`}
          confirmLabel="Archive"
          onCancel={() => setArchiveNode(null)}
          onConfirm={async () => {
            const id = archiveNode.id;
            const ws = archiveNode.workspace_id;
            setArchiveNode(null);
            try {
              await rawCall("DELETE", `/hierarchy-nodes/${id}`);
              setNotice("Node archived.");
              await loadWorkspace(ws);
            } catch (e) {
              setError(errText(e));
            }
          }}
        />
      ) : null}
    </div>
  );
}

// ---------------------------------------------------------------- tree rows

function NodeRow(props: {
  id: string;
  depth: number;
  nodes: Record<string, HierarchyNode>;
  childrenOf: Record<string, string[]>;
  expanded: Set<string>;
  selectedId: string | null;
  typeLabel: (n?: HierarchyNode) => string;
  onToggle: (id: string) => void;
  onSelect: (id: string) => void;
  onCreateChild: (n: HierarchyNode) => void;
  onMove: (n: HierarchyNode) => void;
  onArchive: (n: HierarchyNode) => void;
}) {
  const { id, depth, nodes, childrenOf, expanded } = props;
  const node = nodes[id];
  if (!node) return null;
  const kids = childrenOf[id] ?? [];
  const isOpen = expanded.has(id);
  const archived = isArchived(node);
  return (
    <li>
      <div
        className={
          "group flex items-center gap-1 rounded px-1 py-0.5 " +
          (props.selectedId === id ? "bg-indigo-950/70 ring-1 ring-indigo-800" : "hover:bg-slate-900")
        }
        style={{ paddingLeft: depth * 14 + 4 }}
      >
        <button
          type="button"
          className={
            "flex h-6 w-6 shrink-0 items-center justify-center rounded text-xs text-slate-400 " +
            (kids.length ? "hover:bg-slate-800" : "opacity-0")
          }
          onClick={() => {
            if (kids.length) props.onToggle(id);
          }}
          aria-label={isOpen ? "Collapse" : "Expand"}
        >
          {isOpen ? "−" : "+"}
        </button>
        <button
          type="button"
          className="flex min-w-0 flex-1 items-center gap-2 py-0.5 text-left"
          onClick={() => props.onSelect(id)}
        >
          <Badge className="shrink-0 normal-case">{props.typeLabel(node)}</Badge>
          <span className={"truncate text-sm " + (archived ? "text-slate-500 line-through" : "text-slate-200")}>
            {node.name}
          </span>
        </button>
        <span className="hidden shrink-0 gap-1 group-hover:flex">
          <Button variant="ghost" size="sm" onClick={() => props.onCreateChild(node)} title="Create child">
            +
          </Button>
          <Button variant="ghost" size="sm" onClick={() => props.onMove(node)} title="Move node">
            move
          </Button>
          {!archived ? (
            <Button variant="ghost" size="sm" onClick={() => props.onArchive(node)} title="Archive node">
              archive
            </Button>
          ) : null}
        </span>
      </div>
      {isOpen && kids.length > 0 ? (
        <ul>
          {kids.map((kid) => (
            <NodeRow
              key={kid}
              id={kid}
              depth={depth + 1}
              nodes={nodes}
              childrenOf={childrenOf}
              expanded={expanded}
              selectedId={props.selectedId}
              typeLabel={props.typeLabel}
              onToggle={props.onToggle}
              onSelect={props.onSelect}
              onCreateChild={props.onCreateChild}
              onMove={props.onMove}
              onArchive={props.onArchive}
            />
          ))}
        </ul>
      ) : null}
    </li>
  );
}

function FlatRow(props: {
  node?: HierarchyNode;
  typeLabel: string;
  selected: boolean;
  onSelect: () => void;
}) {
  const node = props.node;
  if (!node) return null;
  return (
    <li>
      <button
        type="button"
        onClick={props.onSelect}
        className={
          "flex w-full items-center gap-2 rounded px-2 py-1 text-left text-sm " +
          (props.selected ? "bg-indigo-950/70 ring-1 ring-indigo-800" : "hover:bg-slate-900")
        }
      >
        <Badge className="normal-case">{props.typeLabel}</Badge>
        <span className="truncate text-slate-200">{node.name}</span>
        <span className="ml-auto shrink-0 text-xs text-slate-500">depth {formatNumber(node.depth)}</span>
      </button>
    </li>
  );
}

// ---------------------------------------------------------------- detail pane

function NodeDetail(props: {
  node: HierarchyNode | null;
  typeLabel: string;
  onCreateChild: (n: HierarchyNode) => void;
  onMove: (n: HierarchyNode) => void;
}) {
  const { node } = props;
  const [ancestors, setAncestors] = useState<HierarchyNode[]>([]);
  const [descendants, setDescendants] = useState<HierarchyNode[]>([]);
  const [entities, setEntities] = useState<EntityRecord[]>([]);
  const [detailLoading, setDetailLoading] = useState(false);
  const [detailError, setDetailError] = useState<string | null>(null);

  useEffect(() => {
    if (!node) {
      setAncestors([]);
      setDescendants([]);
      setEntities([]);
      return;
    }
    let alive = true;
    setAncestors([]);
    setDescendants([]);
    setEntities([]);
    setDetailLoading(true);
    setDetailError(null);
    (async () => {
      const [anc, desc, ents] = await Promise.all([
        getHierarchyAncestors(node.id).catch(() => [] as HierarchyNode[]),
        getHierarchyDescendants(node.id).catch(() => [] as HierarchyNode[]),
        rawCall<EntityRecord[]>(
          "GET",
          `/entities?workspace_id=${encodeURIComponent(node.workspace_id)}&node_id=${encodeURIComponent(node.id)}&limit=100`,
        ).catch(() => [] as EntityRecord[]),
      ]);
      if (!alive) return;
      setAncestors(anc);
      setDescendants(desc);
      setEntities(ents);
      setDetailLoading(false);
    })();
    return () => {
      alive = false;
    };
  }, [node]);

  if (!node) {
    return (
      <Card className="p-6">
        <EmptyState title="No node selected" description="Select a node in the tree to inspect it." />
      </Card>
    );
  }

  return (
    <Card className="p-4">
      {detailLoading && ancestors.length === 0 && descendants.length === 0 && entities.length === 0 ? (
        <div className="mb-3 flex items-center gap-2 text-sm text-slate-400">
          <Spinner label="" /> Loading detail...
        </div>
      ) : null}
      {detailError ? <Banner kind="error" text={detailError} /> : null}

      <div className="mb-1 flex flex-wrap items-center gap-2">
        <h2 className="text-base font-semibold text-slate-100">{node.name}</h2>
        <Badge variant="indigo" className="normal-case">{props.typeLabel}</Badge>
        {isArchived(node) ? <Badge variant="red">archived</Badge> : null}
        <span className="ml-auto flex gap-2">
          <Button size="sm" onClick={() => props.onCreateChild(node)}>
            Create child
          </Button>
          <Button size="sm" variant="outline" onClick={() => props.onMove(node)}>
            Move
          </Button>
        </span>
      </div>

      {ancestors.length > 0 ? (
        <div className="mb-3 flex flex-wrap items-center gap-1 text-xs text-slate-400">
          <span className="text-slate-500">Path:</span>
          {ancestors.map((a) => (
            <span key={a.id} className="flex items-center gap-1">
              <span className="rounded bg-slate-900 px-1.5 py-0.5 text-slate-300">{a.name}</span>
              <span className="text-slate-600">/</span>
            </span>
          ))}
          <span className="rounded bg-indigo-950 px-1.5 py-0.5 text-indigo-200">{node.name}</span>
        </div>
      ) : null}

      <div className="grid grid-cols-2 gap-3 text-sm md:grid-cols-4">
        <Fact label="Node ID" value={node.id} mono />
        <Fact label="Schema ID" value={node.schema_id || "-"} mono />
        <Fact label="Depth" value={formatNumber(node.depth)} />
        <Fact label="Path" value={node.path || "-"} mono />
        <Fact label="Descendants" value={formatNumber(descendants.length)} />
        <Fact label="Related entities" value={formatNumber(entities.length)} />
        <Fact label="Created" value={formatDateTime(node.created_at) || "-"} />
        <Fact label="Updated" value={formatDateTime(node.updated_at) || "-"} />
      </div>

      <section className="mt-4">
        <h3 className="mb-1 text-xs font-semibold uppercase tracking-wide text-slate-400">Metadata</h3>
        <pre className="max-h-52 overflow-auto rounded border border-slate-800 bg-slate-950 p-3 text-xs leading-relaxed text-slate-300">
          {JSON.stringify(node.metadata ?? {}, null, 2)}
        </pre>
      </section>

      <section className="mt-4">
        <h3 className="mb-1 text-xs font-semibold uppercase tracking-wide text-slate-400">
          Related entities
        </h3>
        {entities.length === 0 ? (
          <p className="text-sm text-slate-500">No entities bound to this node.</p>
        ) : (
          <table className="w-full text-sm">
            <thead>
              <tr className="border-b border-slate-800 text-left text-xs uppercase tracking-wide text-slate-500">
                <th className="py-1 pr-3 font-medium">Title</th>
                <th className="py-1 pr-3 font-medium">Type</th>
                <th className="py-1 font-medium">Status</th>
              </tr>
            </thead>
            <tbody>
              {entities.map((e) => (
                <tr key={e.id} className="border-b border-slate-900">
                  <td className="py-1 pr-3 text-slate-200">{e.title}</td>
                  <td className="py-1 pr-3 text-slate-400">{e.type_key}</td>
                  <td className="py-1 text-slate-400">{e.status ?? "-"}</td>
                </tr>
              ))}
            </tbody>
          </table>
        )}
      </section>
    </Card>
  );
}

function Fact(props: { label: string; value: string; mono?: boolean }) {
  return (
    <div className="rounded border border-slate-800 bg-slate-900/50 p-2">
      <div className="text-xs text-slate-500">{props.label}</div>
      <div
        title={props.value}
        className={
          "min-w-0 text-slate-200 " + (props.mono ? "break-all font-mono text-xs" : "break-words text-sm")
        }
      >
        {props.value}
      </div>
    </div>
  );
}

// ---------------------------------------------------------------- dialogs

function CreateChildDialog(props: {
  parent: HierarchyNode;
  types: Record<string, TypeSummary>;
  onClose: () => void;
  onCreated: (msg: string) => void | Promise<void>;
}) {
  const typeKeys = Object.keys(props.types);
  const [typeKey, setTypeKey] = useState(typeKeys[0] ?? "");
  const [name, setName] = useState("");
  const [description, setDescription] = useState("");
  const [metadata, setMetadata] = useState("");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);

  const submit = async () => {
    if (!name.trim()) {
      setError("Name is required.");
      return;
    }
    let metadataParsed: unknown = undefined;
    if (metadata.trim()) {
      try {
        metadataParsed = JSON.parse(metadata);
      } catch {
        setError("Metadata must be valid JSON.");
        return;
      }
    }
    setBusy(true);
    setError(null);
    try {
      await rawCall("POST", "/hierarchy-nodes", {
        workspace_id: props.parent.workspace_id,
        schema_id: props.parent.schema_id,
        node_type_key: typeKey,
        parent_id: props.parent.id,
        name: name.trim(),
        description: description.trim(),
        ...(metadataParsed !== undefined ? { metadata: metadataParsed } : {}),
      });
      await props.onCreated(`Child node "${name.trim()}" created.`);
    } catch (e) {
      setError(errText(e));
    } finally {
      setBusy(false);
    }
  };

  return (
    <Dialog open onClose={props.onClose} title={`Create child of "${props.parent.name}"`}>
      <div className="space-y-3">
        {error ? <Banner kind="error" text={error} /> : null}
        <Field label="Node type">
          <Select value={typeKey} onChange={(e) => setTypeKey(e.target.value)}>
            {typeKeys.map((k) => (
              <option key={k} value={k}>
                {props.types[k]?.label_singular ?? k}
                {props.types[k]?.is_board ? " (board)" : props.types[k]?.is_container ? " (container)" : ""}
              </option>
            ))}
          </Select>
        </Field>
        <Field label="Name">
          <Input value={name} onChange={(e) => setName(e.target.value)} placeholder="e.g. Platform Team" />
        </Field>
        <Field label="Description">
          <Textarea rows={2} value={description} onChange={(e) => setDescription(e.target.value)} />
        </Field>
        <Field label="Metadata (JSON, optional)">
          <Textarea rows={3} value={metadata} onChange={(e) => setMetadata(e.target.value)} placeholder='{"owner": "alice"}' />
        </Field>
        <DialogActions onClose={props.onClose} busy={busy} confirmLabel="Create" onConfirm={() => void submit()} />
      </div>
    </Dialog>
  );
}

function MoveNodeDialog(props: {
  node: HierarchyNode;
  workspaceId: string;
  onClose: () => void;
  onMoved: (msg: string, parent?: HierarchyNode) => void | Promise<void>;
}) {
  const [query, setQuery] = useState("");
  const [results, setResults] = useState<HierarchyNode[]>([]);
  const [targetId, setTargetId] = useState<string>("");
  const [toRoot, setToRoot] = useState(false);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [searching, setSearching] = useState(false);

  const search = useCallback(async () => {
    setSearching(true);
    try {
      const page = await searchHierarchy(props.workspaceId, query, { limit: 25 });
      setResults(page.items.filter((n) => n.id !== props.node.id));
    } catch (e) {
      setError(errText(e));
    } finally {
      setSearching(false);
    }
  }, [props.workspaceId, props.node.id, query]);

  useEffect(() => {
    void search();
  }, [search]);

  const submit = async () => {
    if (!toRoot && !targetId) {
      setError("Pick a target parent node, or choose Move to root.");
      return;
    }
    setBusy(true);
    setError(null);
    try {
      await rawCall("POST", `/hierarchy-nodes/${props.node.id}/move`, {
        new_parent_id: toRoot ? null : targetId,
      });
      const parent = toRoot ? undefined : results.find((n) => n.id === targetId);
      await props.onMoved(`Node "${props.node.name}" moved.`, parent);
    } catch (e) {
      setError(errText(e));
    } finally {
      setBusy(false);
    }
  };

  return (
    <Dialog open onClose={props.onClose} title={`Move "${props.node.name}"`}>
      <div className="space-y-3">
        {error ? <Banner kind="error" text={error} /> : null}
        <div className="flex gap-2">
          <Input
            placeholder="Search target parent by name..."
            value={query}
            onChange={(e) => setQuery(e.target.value)}
            className="flex-1"
          />
          <Button variant="outline" onClick={() => void search()}>Search</Button>
        </div>
        <label className="flex items-center gap-2 text-sm text-slate-300">
          <input type="checkbox" checked={toRoot} onChange={(e) => setToRoot(e.target.checked)} />
          Move to root level
        </label>
        <div className="max-h-56 space-y-1 overflow-auto rounded border border-slate-800 p-1">
          {searching ? (
            <div className="flex items-center gap-2 p-2 text-sm text-slate-400">
              <Spinner label="" /> Searching...
            </div>
          ) : results.length === 0 ? (
            <p className="p-2 text-sm text-slate-500">No candidate nodes.</p>
          ) : (
            results.map((n) => (
              <label
                key={n.id}
                className={
                  "flex cursor-pointer items-center gap-2 rounded px-2 py-1 text-sm " +
                  (targetId === n.id ? "bg-indigo-950/70" : "hover:bg-slate-900")
                }
              >
                <input
                  type="radio"
                  name="move-target"
                  checked={targetId === n.id}
                  onChange={() => {
                    setTargetId(n.id);
                    setToRoot(false);
                  }}
                />
                <Badge className="normal-case">{n.node_type_key}</Badge>
                <span className="truncate text-slate-200">{n.name}</span>
                <span className="ml-auto text-xs text-slate-500">{n.path}</span>
              </label>
            ))
          )}
        </div>
        <p className="text-xs text-slate-500">
          The backend prevents cycles and rewrites the subtree paths of all descendants.
        </p>
        <DialogActions onClose={props.onClose} busy={busy} confirmLabel="Move" onConfirm={() => void submit()} />
      </div>
    </Dialog>
  );
}

function ConfirmDialog(props: {
  title: string;
  body: string;
  confirmLabel: string;
  onCancel: () => void;
  onConfirm: () => void | Promise<void>;
}) {
  const [busy, setBusy] = useState(false);
  return (
    <Dialog open onClose={props.onCancel} title={props.title}>
      <p className="text-sm text-slate-300">{props.body}</p>
      <DialogActions
        onClose={props.onCancel}
        busy={busy}
        confirmLabel={props.confirmLabel}
        confirmVariant="destructive"
        onConfirm={async () => {
          setBusy(true);
          try {
            await props.onConfirm();
          } finally {
            setBusy(false);
          }
        }}
      />
    </Dialog>
  );
}
