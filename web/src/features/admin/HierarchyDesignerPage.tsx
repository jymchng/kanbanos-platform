/**
 * HierarchyDesignerPage — visual editor for hierarchy_schema configurations.
 *
 * Lifecycle follows the configuration engine (PRD 8): definitions are listed
 * with domain=hierarchy_schema, edited on a local document copy, saved as a
 * new draft version (PUT /configurations/{id}/draft), validated
 * (GET /configurations/{id}/validate) and published via the typed
 * publishConfig helper. Version history and the effective
 * (inheritance-resolved) document are shown alongside the editor.
 *
 * lib/api usage: listConfigs, getConfigEffective and publishConfig are typed
 * helpers. Draft update, versions, validate and create have no typed helper
 * in the scaffold client (which also has no generic `api` export), so they
 * go through a local rawCall() mirroring the client conventions (bearer
 * token from storage, /api/v1 base, {data} envelope unwrapping).
 */
import { useCallback, useEffect, useId, useMemo, useState } from "react";
import { getConfigEffective, getToken, listConfigs, listWorkspaces, publishConfig } from "@/lib/api";
import type { ConfigDefinition, ConfigVersion, Workspace } from "@/lib/api";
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
import { NeedsPermission, useMayAdminister } from "./tenantPermission";

// ---------------------------------------------------------------- helpers

interface NodeTypeSpec {
  key: string;
  label: string;
  label_plural?: string;
  description?: string;
  is_container: boolean;
  is_board: boolean;
}

interface RelationshipSpec {
  parent: string;
  child: string;
  required?: boolean;
  ordered?: boolean;
}

interface SchemaDocument {
  name: string;
  description?: string;
  node_types: NodeTypeSpec[];
  relationships: RelationshipSpec[];
}

interface EffectiveResponse {
  version: ConfigVersion;
  inheritance_chain?: unknown[];
}

interface ValidationIssue {
  path: string;
  code: string;
  message: string;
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

function asDocument(v: unknown): SchemaDocument {
  const d = (v ?? {}) as Partial<SchemaDocument>;
  return {
    ...d,
    name: d.name ?? "",
    description: d.description ?? "",
    node_types: Array.isArray(d.node_types) ? d.node_types : [],
    relationships: Array.isArray(d.relationships) ? d.relationships : [],
  };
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

function Field(props: { label: string; children: React.ReactNode }) {
  return (
    <label className="block text-sm">
      <span className="mb-1 block text-slate-300">{props.label}</span>
      {props.children}
    </label>
  );
}

const TABS = ["editor", "versions", "effective", "validation"] as const;
type Tab = (typeof TABS)[number];

// ---------------------------------------------------------------- page

export default function HierarchyDesignerPage() {
  const [configs, setConfigs] = useState<ConfigDefinition[]>([]);
  const [selectedId, setSelectedId] = useState<string | null>(null);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState<string | null>(null);
  const [notice, setNotice] = useState<string | null>(null);

  const [doc, setDoc] = useState<SchemaDocument | null>(null);
  const [savedDoc, setSavedDoc] = useState<SchemaDocument | null>(null);
  const [changeSummary, setChangeSummary] = useState("");
  const [versions, setVersions] = useState<ConfigVersion[]>([]);
  const [effective, setEffective] = useState<EffectiveResponse | null>(null);
  const [issues, setIssues] = useState<ValidationIssue[] | null>(null);
  const [tab, setTab] = useState<Tab>("editor");
  const [busy, setBusy] = useState(false);
  const mayEdit = useMayAdminister("configure", "configuration");
  const [showCreate, setShowCreate] = useState(false);

  const selected = configs.find((c) => c.id === selectedId) ?? null;
  const dirty = useMemo(
    () => !!doc && !!savedDoc && JSON.stringify(doc) !== JSON.stringify(savedDoc),
    [doc, savedDoc],
  );

  const loadList = useCallback(async () => {
    setLoading(true);
    setError(null);
    try {
      const page = await listConfigs("hierarchy_schema");
      setConfigs(page.items);
      setSelectedId((cur) => (cur && page.items.some((c) => c.id === cur) ? cur : page.items[0]?.id ?? null));
    } catch (e) {
      setError(errText(e));
    } finally {
      setLoading(false);
    }
  }, []);

  useEffect(() => {
    void loadList();
  }, [loadList]);

  const loadDetail = useCallback(async (id: string) => {
    setBusy(true);
    setError(null);
    setIssues(null);
    try {
      const vs = await rawCall<ConfigVersion[]>("GET", `/configurations/${id}/versions`);
      const sorted = [...(Array.isArray(vs) ? vs : [])].sort((a, b) => b.version - a.version);
      setVersions(sorted);
      const d = asDocument(sorted[0]?.document);
      setDoc(d);
      setSavedDoc(d);
      setChangeSummary("");
      try {
        setEffective((await getConfigEffective(id)) as unknown as EffectiveResponse);
      } catch {
        setEffective(null);
      }
    } catch (e) {
      setError(errText(e));
    } finally {
      setBusy(false);
    }
  }, []);

  useEffect(() => {
    if (selectedId) void loadDetail(selectedId);
  }, [selectedId, loadDetail]);

  const saveDraft = async () => {
    if (!selectedId || !doc) return;
    setBusy(true);
    setError(null);
    try {
      await rawCall("PUT", `/configurations/${selectedId}/draft`, {
        document: doc,
        change_summary: changeSummary || "draft update from designer",
      });
      setNotice("Draft saved as a new version.");
      await loadDetail(selectedId);
      await loadList();
    } catch (e) {
      setError(errText(e));
    } finally {
      setBusy(false);
    }
  };

  const publish = async () => {
    if (!selectedId) return;
    setBusy(true);
    setError(null);
    try {
      await publishConfig(selectedId, changeSummary || "published from designer");
      setNotice("Configuration published.");
      await loadDetail(selectedId);
      await loadList();
    } catch (e) {
      setError(errText(e));
    } finally {
      setBusy(false);
    }
  };

  const runValidate = async () => {
    if (!selectedId) return;
    setBusy(true);
    setError(null);
    try {
      const res = await rawCall<{ issues: ValidationIssue[]; valid: boolean }>(
        "GET",
        `/configurations/${selectedId}/validate`,
      );
      setIssues(res?.issues ?? []);
      setTab("validation");
    } catch (e) {
      setError(errText(e));
    } finally {
      setBusy(false);
    }
  };

  return (
    <div className="space-y-4 px-4 py-6 md:px-6">
      <div className="flex flex-wrap items-center gap-3 border-b border-slate-800 pb-2">
        <h1 className="text-sm font-bold uppercase tracking-[0.12em] text-slate-200">Hierarchy Schema Designer</h1>
        <div className="ml-auto flex gap-2">
          {mayEdit ? (
            <Button variant="outline" onClick={() => setShowCreate(true)}>New schema</Button>
          ) : null}
          <Button variant="ghost" onClick={() => void loadList()}>Reload</Button>
        </div>
      </div>

      {mayEdit ? null : <NeedsPermission action="Changing a schema" permission="configure" />}
      {error ? <Banner kind="error" text={error} /> : null}
      {notice ? <Banner kind="notice" text={notice} /> : null}

      <div className="grid grid-cols-1 gap-4 lg:grid-cols-[minmax(260px,1fr)_3fr]">
        {/* config list */}
        <Card className="min-w-0 p-3">
          <h2 className="mb-2 text-xs font-semibold uppercase tracking-wide text-slate-400">
            Schemas ({formatNumber(configs.length)})
          </h2>
          {loading ? (
            <div className="flex items-center gap-2 p-2 text-sm text-slate-400">
              <Spinner label="" /> Loading...
            </div>
          ) : configs.length === 0 ? (
            <EmptyState
              title="No hierarchy schemas"
              description="Create the first schema for this tenant."
            />
          ) : (
            <ul className="space-y-1">
              {configs.map((c) => (
                <li key={c.id}>
                  <button
                    type="button"
                    onClick={() => setSelectedId(c.id)}
                    className={
                      "w-full rounded px-2 py-1.5 text-left " +
                      (c.id === selectedId ? "bg-indigo-950/70 ring-1 ring-indigo-800" : "hover:bg-slate-900")
                    }
                  >
                    <div className="flex items-center gap-2">
                      <span className="truncate text-sm text-slate-200">{c.name}</span>
                      <Badge className="ml-auto shrink-0 normal-case">{c.status}</Badge>
                    </div>
                    <div className="mt-0.5 flex items-center gap-2 text-xs text-slate-500">
                      <span className="font-mono">{c.key}</span>
                      <span className="ml-auto">v{c.latest_version ?? "-"}</span>
                    </div>
                  </button>
                </li>
              ))}
            </ul>
          )}
        </Card>

        {/* editor */}
        <Card className="min-w-0 p-4">
          {!selected ? (
            <EmptyState title="Select a schema" description="Pick a schema on the left, or create a new one." />
          ) : busy && !doc ? (
            <div className="flex items-center gap-2 p-4 text-sm text-slate-400">
              <Spinner label="" /> Loading document...
            </div>
          ) : (
            <>
              <div className="mb-3 flex flex-wrap items-center gap-2">
                <h2 className="text-base font-semibold text-slate-100">{selected.name}</h2>
                <Badge className="font-mono normal-case">{selected.key}</Badge>
                {dirty ? <Badge variant="amber">unsaved changes</Badge> : null}
              </div>
              <p className="mb-3 text-sm text-slate-400">{selected.description || "No description."}</p>

              <div className="mb-3 flex flex-wrap gap-1 border-b border-slate-800 pb-2">
                {TABS.map((t) => (
                  <button
                    key={t}
                    type="button"
                    onClick={() => setTab(t)}
                    className={
                      "rounded px-3 py-1 text-sm capitalize " +
                      (tab === t ? "bg-indigo-950 text-indigo-200" : "text-slate-400 hover:bg-slate-900")
                    }
                  >
                    {t}
                    {t === "validation" && issues ? (
                      <span className="ml-1 text-xs text-slate-500">({formatNumber(issues.length)})</span>
                    ) : null}
                  </button>
                ))}
                <span className="ml-auto flex items-center gap-2">
                  {mayEdit ? (
                    <>
                      <Input
                        className="w-52"
                        placeholder="Change summary..."
                        value={changeSummary}
                        onChange={(e) => setChangeSummary(e.target.value)}
                      />
                      <Button size="sm" onClick={() => void saveDraft()} disabled={busy || !doc}>Save draft</Button>
                    </>
                  ) : null}
                  <Button size="sm" variant="outline" onClick={() => void runValidate()} disabled={busy}>Validate</Button>
                  {mayEdit ? (
                    <Button size="sm" onClick={() => void publish()} disabled={busy}>Publish</Button>
                  ) : null}
                </span>
              </div>

              {tab === "editor" && doc ? (
                <fieldset disabled={!mayEdit} className="min-w-0"><EditorTab doc={doc} onChange={setDoc} /></fieldset>
              ) : null}
              {tab === "versions" ? <VersionsTab versions={versions} /> : null}
              {tab === "effective" ? <EffectiveTab effective={effective} /> : null}
              {tab === "validation" ? <IssuesTab issues={issues} /> : null}
            </>
          )}
        </Card>
      </div>

      {showCreate ? (
        <CreateSchemaDialog
          onClose={() => setShowCreate(false)}
          onCreated={async (id, msg) => {
            setShowCreate(false);
            setNotice(msg);
            await loadList();
            setSelectedId(id);
          }}
        />
      ) : null}
    </div>
  );
}

// ---------------------------------------------------------------- tabs

function EditorTab(props: { doc: SchemaDocument; onChange: (d: SchemaDocument) => void }) {
  const { doc, onChange } = props;
  const [ntKey, setNtKey] = useState("");
  const [ntLabel, setNtLabel] = useState("");
  const [ntContainer, setNtContainer] = useState(true);
  const [ntBoard, setNtBoard] = useState(false);
  const [relParent, setRelParent] = useState("");
  const [relChild, setRelChild] = useState("");

  const addNodeType = () => {
    const key = ntKey.trim();
    if (!key || !ntLabel.trim()) return;
    if (doc.node_types.some((t) => t.key === key)) return;
    onChange({
      ...doc,
      node_types: [
        ...doc.node_types,
        { key, label: ntLabel.trim(), is_container: ntContainer, is_board: ntBoard },
      ],
    });
    setNtKey("");
    setNtLabel("");
    setNtContainer(true);
    setNtBoard(false);
  };

  const addRelationship = () => {
    if (!relParent || !relChild || relParent === relChild) return;
    if (doc.relationships.some((r) => r.parent === relParent && r.child === relChild)) return;
    onChange({
      ...doc,
      relationships: [...doc.relationships, { parent: relParent, child: relChild }],
    });
    setRelParent("");
    setRelChild("");
  };

  const typeKeys = doc.node_types.map((t) => t.key);

  return (
    <div className="space-y-4">
      <div className="grid grid-cols-1 gap-3 md:grid-cols-2">
        <Field label="Schema name (document)">
          <Input value={doc.name} onChange={(e) => onChange({ ...doc, name: e.target.value })} />
        </Field>
        <Field label="Description (document)">
          <Input
            value={doc.description ?? ""}
            onChange={(e) => onChange({ ...doc, description: e.target.value })}
          />
        </Field>
      </div>

      <section>
        <h3 className="mb-2 text-xs font-semibold uppercase tracking-wide text-slate-400">Node types</h3>
        <div className="mb-3 grid grid-cols-2 gap-2 md:grid-cols-3 xl:grid-cols-4">
          {doc.node_types.map((t) => (
            <div key={t.key} className="rounded border border-slate-800 bg-slate-900/60 p-2 text-sm">
              <div className="flex items-center gap-2">
                <span className="truncate font-medium text-slate-100">{t.label}</span>
                <button
                  type="button"
                  className="ml-auto inline-flex min-h-6 min-w-6 items-center justify-center text-xs text-red-400 hover:text-red-300"
                  onClick={() =>
                    onChange({
                      ...doc,
                      node_types: doc.node_types.filter((x) => x.key !== t.key),
                      relationships: doc.relationships.filter(
                        (r) => r.parent !== t.key && r.child !== t.key,
                      ),
                    })
                  }
                  title="Remove node type and its relationships"
                >
                  remove
                </button>
              </div>
              <div className="mt-1 flex flex-wrap items-center gap-1 text-xs text-slate-400">
                <span className="font-mono">{t.key}</span>
                {t.is_container ? <Badge className="normal-case">container</Badge> : null}
                {t.is_board ? <Badge variant="amber" className="normal-case">board</Badge> : null}
              </div>
            </div>
          ))}
        </div>
        <div className="flex flex-wrap items-end gap-2 rounded border border-slate-800 bg-slate-950/60 p-2">
          <Field label="Key">
            <Input className="w-40" value={ntKey} onChange={(e) => setNtKey(e.target.value)} placeholder="team" />
          </Field>
          <Field label="Label">
            <Input className="w-40" value={ntLabel} onChange={(e) => setNtLabel(e.target.value)} placeholder="Team" />
          </Field>
          <label className="flex items-center gap-1.5 pb-1.5 text-sm text-slate-300">
            <input type="checkbox" checked={ntContainer} onChange={(e) => setNtContainer(e.target.checked)} />
            is_container
          </label>
          <label className="flex items-center gap-1.5 pb-1.5 text-sm text-slate-300">
            <input type="checkbox" checked={ntBoard} onChange={(e) => setNtBoard(e.target.checked)} />
            is_board
          </label>
          <Button size="sm" onClick={addNodeType}>Add node type</Button>
        </div>
      </section>

      <section>
        <h3 className="mb-2 text-xs font-semibold uppercase tracking-wide text-slate-400">Relationships</h3>
        {doc.relationships.length === 0 ? (
          <p className="mb-2 text-sm text-slate-500">No parent-child rules defined.</p>
        ) : (
          <div className="overflow-x-auto">
          <table className="mb-3 w-full text-sm">
            <thead>
              <tr className="border-b border-slate-800 text-left text-xs uppercase tracking-wide text-slate-500">
                <th className="py-1 pr-3 font-medium">Parent</th>
                <th className="py-1 pr-3 font-medium">Child</th>
                <th className="py-1 font-medium"><span className="sr-only">Remove</span></th>
              </tr>
            </thead>
            <tbody>
              {doc.relationships.map((r, i) => (
                <tr key={`${r.parent}-${r.child}-${i}`} className="border-b border-slate-900">
                  <td className="py-1 pr-3">
                    <Select
                      className="w-44"
                      value={r.parent}
                      onChange={(e) => {
                        const rels = [...doc.relationships];
                        rels[i] = { ...r, parent: e.target.value };
                        onChange({ ...doc, relationships: rels });
                      }}
                    >
                      {typeKeys.map((k) => (
                        <option key={k} value={k}>{k}</option>
                      ))}
                    </Select>
                  </td>
                  <td className="py-1 pr-3">
                    <Select
                      className="w-44"
                      value={r.child}
                      onChange={(e) => {
                        const rels = [...doc.relationships];
                        rels[i] = { ...r, child: e.target.value };
                        onChange({ ...doc, relationships: rels });
                      }}
                    >
                      {typeKeys.map((k) => (
                        <option key={k} value={k}>{k}</option>
                      ))}
                    </Select>
                  </td>
                  <td className="py-1 text-right">
                    <button
                      type="button"
                      className="inline-flex min-h-6 min-w-6 items-center justify-center text-xs text-red-400 hover:text-red-300"
                      onClick={() =>
                        onChange({
                          ...doc,
                          relationships: doc.relationships.filter((_, idx) => idx !== i),
                        })
                      }
                    >
                      remove
                    </button>
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
          </div>
        )}
        <div className="flex flex-wrap items-end gap-2 rounded border border-slate-800 bg-slate-950/60 p-2">
          <Field label="Parent type">
            <Select className="w-44" value={relParent} onChange={(e) => setRelParent(e.target.value)}>
              <option value="">select...</option>
              {typeKeys.map((k) => (
                <option key={k} value={k}>{k}</option>
              ))}
            </Select>
          </Field>
          <Field label="Child type">
            <Select className="w-44" value={relChild} onChange={(e) => setRelChild(e.target.value)}>
              <option value="">select...</option>
              {typeKeys.map((k) => (
                <option key={k} value={k}>{k}</option>
              ))}
            </Select>
          </Field>
          <Button size="sm" onClick={addRelationship}>Add relationship</Button>
        </div>
      </section>
    </div>
  );
}

function VersionsTab(props: { versions: ConfigVersion[] }) {
  const [openVersion, setOpenVersion] = useState<number | null>(null);
  if (props.versions.length === 0) {
    return <p className="text-sm text-slate-500">No versions yet. Save a draft to create one.</p>;
  }
  return (
    <div className="space-y-2">
      <table className="w-full text-sm">
        <thead>
          <tr className="border-b border-slate-800 text-left text-xs uppercase tracking-wide text-slate-500">
            <th className="py-1 pr-3 font-medium">Version</th>
            <th className="py-1 pr-3 font-medium">Status</th>
            <th className="py-1 pr-3 font-medium">Change summary</th>
            <th className="py-1 font-medium">Created</th>
          </tr>
        </thead>
        <tbody>
          {props.versions.map((v) => (
            <tr
              key={v.id}
              className="cursor-pointer border-b border-slate-900 hover:bg-slate-900/60"
              onClick={() => setOpenVersion(openVersion === v.version ? null : v.version)}
            >
              <td className="py-1.5 pr-3 font-mono text-slate-200">
                {/* Its click bubbles to the row, which toggles the document. */}
                <button
                  type="button"
                  aria-expanded={openVersion === v.version}
                  className="rounded focus:outline-none focus-visible:ring-2 focus-visible:ring-indigo-500"
                >
                  v{v.version}
                </button>
              </td>
              <td className="py-1.5 pr-3">
                <Badge className="normal-case">{v.status}</Badge>
              </td>
              <td className="py-1.5 pr-3 text-slate-300">{v.change_summary || "-"}</td>
              <td className="py-1.5 text-slate-500">
                {formatDateTime(v.created_at) || "-"}
              </td>
            </tr>
          ))}
        </tbody>
      </table>
      {openVersion !== null
        ? props.versions
            .filter((v) => v.version === openVersion)
            .map((v) => (
              <pre
                key={`doc-${v.id}`}
                className="max-h-72 overflow-auto rounded border border-slate-800 bg-slate-950 p-3 text-xs text-slate-300"
              >
                {JSON.stringify(v.document, null, 2)}
              </pre>
            ))
        : null}
    </div>
  );
}

function EffectiveTab(props: { effective: EffectiveResponse | null }) {
  if (!props.effective) {
    return (
      <p className="text-sm text-slate-500">
        Effective document unavailable (publish first, or no inheritance chain).
      </p>
    );
  }
  const chain = props.effective.inheritance_chain ?? [];
  return (
    <div className="space-y-3">
      <div>
        <h3 className="mb-1 text-xs font-semibold uppercase tracking-wide text-slate-400">
          Inheritance chain
        </h3>
        {chain.length === 0 ? (
          <p className="text-sm text-slate-500">Standalone definition (no parent).</p>
        ) : (
          <ol className="list-inside list-decimal space-y-0.5 text-xs text-slate-300">
            {chain.map((c, i) => (
              <li key={i} className="font-mono">{JSON.stringify(c)}</li>
            ))}
          </ol>
        )}
      </div>
      <div>
        <h3 className="mb-1 text-xs font-semibold uppercase tracking-wide text-slate-400">
          Effective document (v{props.effective.version?.version})
        </h3>
        <pre className="max-h-80 overflow-auto rounded border border-slate-800 bg-slate-950 p-3 text-xs text-slate-300">
          {JSON.stringify(props.effective.version?.document ?? {}, null, 2)}
        </pre>
      </div>
    </div>
  );
}

function IssuesTab(props: { issues: ValidationIssue[] | null }) {
  if (props.issues === null) {
    return <p className="text-sm text-slate-500">Run Validate to check the draft document.</p>;
  }
  if (props.issues.length === 0) {
    return <Banner kind="notice" text="Document is valid. Ready to publish." />;
  }
  return (
    <ul className="space-y-1">
      {props.issues.map((iss, i) => (
        <li key={i} className="rounded border border-red-900/60 bg-red-950/40 px-3 py-1.5 text-sm">
          <span className="font-mono text-xs text-red-300">{iss.path}</span>
          <span className="ml-2 text-slate-300">{iss.message}</span>
          <span className="ml-2 text-xs text-slate-500">({iss.code})</span>
        </li>
      ))}
    </ul>
  );
}

// ---------------------------------------------------------------- create

function CreateSchemaDialog(props: {
  onClose: () => void;
  onCreated: (id: string, msg: string) => void | Promise<void>;
}) {
  const [workspaces, setWorkspaces] = useState<Workspace[]>([]);
  const [workspaceId, setWorkspaceId] = useState("");
  const [key, setKey] = useState("");
  const errorId = useId();
  const [name, setName] = useState("");
  const [description, setDescription] = useState("");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);

  useEffect(() => {
    let alive = true;
    (async () => {
      try {
        const page = await listWorkspaces();
        if (alive) setWorkspaces(page.items);
      } catch {
        /* workspace select stays empty; backend accepts tenant-level defs */
      }
    })();
    return () => {
      alive = false;
    };
  }, []);

  const submit = async () => {
    if (!key.trim() || !name.trim()) {
      setError("Key and name are required.");
      return;
    }
    setBusy(true);
    setError(null);
    try {
      const document: SchemaDocument = {
        name: name.trim(),
        description: description.trim(),
        node_types: [{ key: "root", label: "Root", is_container: true, is_board: false }],
        relationships: [],
      };
      const res = await rawCall<{ id: string }>("POST", "/configurations", {
        domain: "hierarchy_schema",
        key: key.trim(),
        name: name.trim(),
        description: description.trim(),
        document,
        change_summary: "initial draft",
        ...(workspaceId ? { workspace_id: workspaceId } : {}),
      });
      await props.onCreated(res.id, `Schema "${name.trim()}" created as draft.`);
    } catch (e) {
      setError(errText(e));
    } finally {
      setBusy(false);
    }
  };

  return (
    <Dialog open onClose={props.onClose} title="New hierarchy schema">
      <div className="space-y-3">
        {error ? <Banner id={errorId} kind="error" text={error} /> : null}
        <Field label="Key (stable identifier)">
          <Input value={key} onChange={(e) => setKey(e.target.value)} placeholder="engineering_org" />
        </Field>
        <Field label="Name">
          <Input value={name} onChange={(e) => setName(e.target.value)} placeholder="Engineering Organization" />
        </Field>
        <Field label="Description">
          <Textarea rows={2} value={description} onChange={(e) => setDescription(e.target.value)} />
        </Field>
        <Field label="Workspace scope (optional)">
          <Select value={workspaceId} onChange={(e) => setWorkspaceId(e.target.value)}>
            <option value="">tenant-wide</option>
            {workspaces.map((w) => (
              <option key={w.id} value={w.id}>{w.name}</option>
            ))}
          </Select>
        </Field>
        <p className="text-xs text-slate-500">
          The draft starts with a single "root" node type; edit it after creation.
        </p>
        <div className="flex justify-end gap-2 border-t border-slate-800 pt-3">
          <Button variant="outline" onClick={props.onClose}>Cancel</Button>
          <Button onClick={() => void submit()} disabled={busy}>Create</Button>
        </div>
      </div>
    </Dialog>
  );
}
