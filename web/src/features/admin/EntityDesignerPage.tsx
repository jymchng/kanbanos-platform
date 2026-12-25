/**
 * EntityDesignerPage — entity type designer and instance browser.
 *
 * Top: entity type list + attribute schema editor (the 22 declarative
 * attribute types from PRD 10). Create uses POST /entity-types; updates use
 * the same endpoint, which is an upsert keyed by `key`.
 * Bottom: instances browser for the selected type with a dynamic create
 * form generated from the attribute schema (PRD 10.3): text -> Input,
 * long_text -> Textarea, boolean -> checkbox, single_select -> Select,
 * multi_select -> checkbox group, integer/decimal -> number Input,
 * date/datetime -> date input.
 *
 * lib/api usage: listEntityTypes, listEntities and listWorkspaces are typed
 * helpers returning Page<T>. Entity-type upsert and entity create have no
 * typed helper in the scaffold client (which also has no generic `api`
 * export), so they go through a local rawCall() mirroring the client
 * conventions (bearer token from storage, /api/v1 base, envelope unwrap).
 */
import { useCallback, useEffect, useId, useMemo, useRef, useState } from "react";
import { useParams } from "react-router-dom";
import { getToken, listEntities, listEntityTypes, listWorkspaces } from "@/lib/api";
import type { EntityRecord, EntityTypeDefinition, Workspace } from "@/lib/api";
import { Badge } from "@/components/ui/Badge";
import { Button } from "@/components/ui/Button";
import { Card } from "@/components/ui/Card";
import { Dialog } from "@/components/ui/Dialog";
import { EmptyState } from "@/components/ui/EmptyState";
import { ScrollRegion } from "@/components/ui/ScrollRegion";
import { Input } from "@/components/ui/Input";
import { Select } from "@/components/ui/Select";
import { Spinner } from "@/components/ui/Spinner";
import { Textarea } from "@/components/ui/Textarea";
import { formatNumber } from "@/lib/format";
import { NeedsPermission, useMayAdminister } from "./tenantPermission";

// ---------------------------------------------------------------- helpers

const ATTRIBUTE_TYPES = [
  "text", "long_text", "rich_text", "integer", "decimal", "boolean", "date", "datetime",
  "duration", "url", "email", "phone", "single_select", "multi_select", "user_reference",
  "agent_reference", "entity_reference", "file_attachment", "json", "formula", "rating",
  "currency",
] as const;

type AttributeType = (typeof ATTRIBUTE_TYPES)[number];

interface SelectOption {
  value: string;
  label: string;
}

/** Exported for the focused accessibility tests. */
export interface AttributeDef {
  key: string;
  label: string;
  type: AttributeType;
  required: boolean;
  options?: SelectOption[];
  searchable: boolean;
  filterable: boolean;
}

/**
 * An entity type as this page edits it. A save replaces the whole type, so the
 * settings that the page does not show stay on the type, its attributes and
 * their options, and are sent back.
 * Exported for the focused accessibility tests.
 */
export interface EntityTypeLocal {
  id: string;
  key: string;
  name: string;
  description?: string;
  color?: string;
  is_hierarchy_bound?: boolean;
  attributes: AttributeDef[];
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
    | { data?: T; error?: { message?: string } }
    | null;
  if (!res.ok) throw new Error(payload?.error?.message ?? `Request failed (${res.status})`);
  return (payload !== null && payload.data !== undefined ? payload.data : payload) as T;
}

function errText(e: unknown): string {
  if (e instanceof Error) return e.message;
  if (e && typeof e === "object" && "message" in e) return String((e as { message: unknown }).message);
  return String(e);
}

function normAttrs(v: unknown): AttributeDef[] {
  if (!Array.isArray(v)) return [];
  return v.map((raw) => {
    const a = (raw ?? {}) as Record<string, unknown>;
    const opts = Array.isArray(a.options)
      ? a.options.map((o) => {
          if (typeof o === "string") return { value: o, label: o };
          const obj = (o ?? {}) as Record<string, unknown>;
          return { ...obj, value: String(obj.value ?? ""), label: String(obj.label ?? obj.value ?? "") };
        })
      : undefined;
    return {
      ...a,
      key: String(a.key ?? ""),
      label: String(a.label ?? a.key ?? ""),
      type: String(a.type ?? "text") as AttributeType,
      required: !!a.required,
      options: opts,
      searchable: !!a.searchable,
      filterable: !!a.filterable,
    };
  });
}

function normTypes(list: EntityTypeDefinition[]): EntityTypeLocal[] {
  return list.map((t) => {
    const o = t as unknown as Record<string, unknown>;
    return {
      ...o,
      id: String(o.id ?? ""),
      key: String(o.key ?? ""),
      name: String(o.name ?? ""),
      description: o.description ? String(o.description) : undefined,
      color: o.color ? String(o.color) : undefined,
      is_hierarchy_bound: !!o.is_hierarchy_bound,
      attributes: normAttrs(o.attributes),
    };
  });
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

function Field(props: { label: string; children: React.ReactNode; hint?: string }) {
  return (
    <label className="block text-sm">
      <span className="mb-1 block text-slate-300">
        {props.label}
        {props.hint ? <span className="ml-2 text-xs text-slate-500">{props.hint}</span> : null}
      </span>
      {props.children}
    </label>
  );
}

// ---------------------------------------------------------------- page

export default function EntityDesignerPage() {
  const [types, setTypes] = useState<EntityTypeLocal[]>([]);
  const [selectedKey, setSelectedKey] = useState<string | null>(null);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState<string | null>(null);
  const [notice, setNotice] = useState<string | null>(null);
  const [busy, setBusy] = useState(false);
  const mayEdit = useMayAdminister("configure", "entity_type");
  const [showCreate, setShowCreate] = useState(false);

  const selected = types.find((t) => t.key === selectedKey) ?? null;

  const loadList = useCallback(async () => {
    setLoading(true);
    setError(null);
    try {
      const page = await listEntityTypes();
      const list = normTypes(page.items);
      setTypes(list);
      setSelectedKey((cur) => (cur && list.some((t) => t.key === cur) ? cur : list[0]?.key ?? null));
    } catch (e) {
      setError(errText(e));
    } finally {
      setLoading(false);
    }
  }, []);

  useEffect(() => {
    void loadList();
  }, [loadList]);

  const saveType = async (t: EntityTypeLocal) => {
    setBusy(true);
    setError(null);
    try {
      await rawCall("POST", "/entity-types", {
        ...t,
        description: t.description ?? "",
      });
      setNotice(`Entity type "${t.key}" saved (upsert).`);
      await loadList();
    } catch (e) {
      setError(errText(e));
    } finally {
      setBusy(false);
    }
  };

  return (
    <div className="space-y-4 px-4 py-6 md:px-6">
      <div className="flex flex-wrap items-center gap-3 border-b border-slate-800 pb-2">
        <h1 className="text-sm font-bold uppercase tracking-[0.12em] text-slate-200">Entity Types</h1>
        <div className="ml-auto flex gap-2">
          {mayEdit ? (
            <Button variant="outline" onClick={() => setShowCreate(true)}>New entity type</Button>
          ) : null}
          <Button variant="ghost" onClick={() => void loadList()}>Reload</Button>
        </div>
      </div>

      {mayEdit ? null : <NeedsPermission action="Changing entity types" permission="configure" />}
      {error ? <Banner kind="error" text={error} /> : null}
      {notice ? <Banner kind="notice" text={notice} /> : null}

      <div className="grid grid-cols-1 gap-4 lg:grid-cols-[minmax(240px,1fr)_3fr]">
        <Card className="min-w-0 p-3">
          <h2 className="mb-2 text-xs font-semibold uppercase tracking-wide text-slate-400">
            Types ({formatNumber(types.length)})
          </h2>
          {loading ? (
            <div className="flex items-center gap-2 p-2 text-sm text-slate-400">
              <Spinner label="" /> Loading...
            </div>
          ) : types.length === 0 ? (
            <EmptyState title="No entity types" description="Create the first entity type." />
          ) : (
            <ul className="space-y-1">
              {types.map((t) => (
                <li key={t.id}>
                  <button
                    type="button"
                    onClick={() => setSelectedKey(t.key)}
                    className={
                      "w-full rounded px-2 py-1.5 text-left " +
                      (t.key === selectedKey ? "bg-indigo-950/70 ring-1 ring-indigo-800" : "hover:bg-slate-900")
                    }
                  >
                    <div className="flex items-center gap-2">
                      <span className="truncate text-sm text-slate-200">{t.name}</span>
                      {t.is_hierarchy_bound ? <Badge className="ml-auto shrink-0">hierarchy</Badge> : null}
                    </div>
                    <div className="mt-0.5 flex items-center gap-2 text-xs text-slate-500">
                      <span className="font-mono">{t.key}</span>
                      <span className="ml-auto">{formatNumber(t.attributes.length)} attrs</span>
                    </div>
                  </button>
                </li>
              ))}
            </ul>
          )}
        </Card>

        <Card className="min-w-0 p-4">
          {!selected ? (
            <EmptyState title="Select an entity type" description="Pick a type on the left to edit its attributes." />
          ) : (
            <fieldset disabled={!mayEdit} className="min-w-0">
              <TypeEditor type={selected} busy={busy} onSave={saveType} canSave={mayEdit} />
            </fieldset>
          )}
        </Card>
      </div>

      {selected ? (
        <InstancesBrowser entityType={selected} onError={setError} onNotice={setNotice} />
      ) : null}

      {showCreate ? (
        <CreateTypeDialog
          onClose={() => setShowCreate(false)}
          onCreated={async (key, msg) => {
            setShowCreate(false);
            setNotice(msg);
            await loadList();
            setSelectedKey(key);
          }}
        />
      ) : null}
    </div>
  );
}

// ---------------------------------------------------------------- type editor

function TypeEditor(props: {
  type: EntityTypeLocal;
  canSave: boolean;
  busy: boolean;
  onSave: (t: EntityTypeLocal) => void | Promise<void>;
}) {
  const { type, onSave } = props;
  const [draft, setDraft] = useState<EntityTypeLocal>(type);
  const [dirty, setDirty] = useState(false);

  useEffect(() => {
    setDraft(type);
    setDirty(false);
  }, [type]);

  const patch = (next: EntityTypeLocal) => {
    setDraft(next);
    setDirty(true);
  };

  const patchAttr = (idx: number, p: Partial<AttributeDef>) => {
    patch({ ...draft, attributes: draft.attributes.map((a, i) => (i === idx ? { ...a, ...p } : a)) });
  };

  const addAttr = () => {
    const key = `attr_${draft.attributes.length + 1}`;
    patch({
      ...draft,
      attributes: [
        ...draft.attributes,
        {
          key,
          label: `Attribute ${draft.attributes.length + 1}`,
          type: "text",
          required: false,
          searchable: false,
          filterable: false,
        },
      ],
    });
  };

  return (
    <div className="space-y-3">
      <div className="flex flex-wrap items-center gap-2">
        <h2 className="text-base font-semibold text-slate-100">{draft.name}</h2>
        <Badge className="font-mono normal-case">{draft.key}</Badge>
        {dirty ? <Badge variant="amber">unsaved changes</Badge> : null}
        <span className="ml-auto">
          {props.canSave ? (
            <Button size="sm" onClick={() => void onSave(draft)} disabled={props.busy}>
              Save (upsert)
            </Button>
          ) : null}
        </span>
      </div>

      <div className="grid grid-cols-1 gap-3 md:grid-cols-3">
        <Field label="Name">
          <Input value={draft.name} onChange={(e) => patch({ ...draft, name: e.target.value })} />
        </Field>
        <Field label="Key (immutable identifier)">
          <Input value={draft.key} disabled className="font-mono opacity-70" />
        </Field>
        <Field label="Description">
          <Input
            value={draft.description ?? ""}
            onChange={(e) => patch({ ...draft, description: e.target.value })}
          />
        </Field>
      </div>

      <h3 className="text-xs font-semibold uppercase tracking-wide text-slate-400">
        Attributes ({formatNumber(draft.attributes.length)})
      </h3>
      <ScrollRegion label="Attribute schema" className="overflow-x-auto">
        <table className="w-full min-w-[900px] text-sm">
          <thead>
            <tr className="border-b border-slate-800 text-left text-xs uppercase tracking-wide text-slate-500">
              <th className="py-1 pr-2 font-medium">Key</th>
              <th className="py-1 pr-2 font-medium">Label</th>
              <th className="py-1 pr-2 font-medium">Type</th>
              <th className="py-1 pr-2 font-medium">Req.</th>
              <th className="py-1 pr-2 font-medium">Options (comma sep.)</th>
              <th className="py-1 pr-2 font-medium">Search.</th>
              <th className="py-1 pr-2 font-medium">Filt.</th>
              <th className="py-1 font-medium"><span className="sr-only">Remove</span></th>
            </tr>
          </thead>
          <tbody>
            {draft.attributes.map((a, i) => (
              <tr key={i} className="border-b border-slate-900">
                <td className="py-1.5 pr-2">
                  <Input className="w-36 font-mono" value={a.key} onChange={(e) => patchAttr(i, { key: e.target.value })} />
                </td>
                <td className="py-1.5 pr-2">
                  <Input className="w-40" value={a.label} onChange={(e) => patchAttr(i, { label: e.target.value })} />
                </td>
                <td className="py-1.5 pr-2">
                  <Select
                    className="w-40"
                    value={a.type}
                    onChange={(e) => patchAttr(i, { type: e.target.value as AttributeType })}
                  >
                    {ATTRIBUTE_TYPES.map((t) => (
                      <option key={t} value={t}>{t}</option>
                    ))}
                  </Select>
                </td>
                <td className="py-1.5 pr-2 text-center">
                  <input type="checkbox" checked={a.required} onChange={(e) => patchAttr(i, { required: e.target.checked })} />
                </td>
                <td className="py-1.5 pr-2">
                  {a.type === "single_select" || a.type === "multi_select" ? (
                    <Input
                      className="w-56"
                      placeholder="optionA, optionB"
                      value={(a.options ?? []).map((o) => o.value).join(", ")}
                      onChange={(e) =>
                        patchAttr(i, {
                          options: e.target.value
                            .split(",")
                            .map((s) => s.trim())
                            .filter(Boolean)
                            .map((v) => a.options?.find((o) => o.value === v) ?? { value: v, label: v }),
                        })
                      }
                    />
                  ) : (
                    <span className="text-xs text-slate-600">n/a</span>
                  )}
                </td>
                <td className="py-1.5 pr-2 text-center">
                  <input type="checkbox" checked={a.searchable} onChange={(e) => patchAttr(i, { searchable: e.target.checked })} />
                </td>
                <td className="py-1.5 pr-2 text-center">
                  <input type="checkbox" checked={a.filterable} onChange={(e) => patchAttr(i, { filterable: e.target.checked })} />
                </td>
                <td className="py-1.5 text-right">
                  <button
                    type="button"
                    className="inline-flex min-h-6 min-w-6 items-center justify-center text-xs text-red-400 hover:text-red-300"
                    onClick={() => patch({ ...draft, attributes: draft.attributes.filter((_, idx) => idx !== i) })}
                  >
                    remove
                  </button>
                </td>
              </tr>
            ))}
          </tbody>
        </table>
      </ScrollRegion>
      {props.canSave ? (
        <Button size="sm" variant="outline" onClick={addAttr}>+ Add attribute</Button>
      ) : null}
    </div>
  );
}

// ---------------------------------------------------------------- instances

function InstancesBrowser(props: {
  entityType: EntityTypeLocal;
  onError: (msg: string) => void;
  onNotice: (msg: string) => void;
}) {
  const params = useParams();
  const { entityType } = props;
  const [workspaces, setWorkspaces] = useState<Workspace[]>([]);
  const [workspaceId, setWorkspaceId] = useState(params.workspaceId ?? "");
  const [entities, setEntities] = useState<EntityRecord[]>([]);
  const [loading, setLoading] = useState(false);
  const [showCreate, setShowCreate] = useState(false);

  useEffect(() => {
    let alive = true;
    (async () => {
      try {
        const page = await listWorkspaces();
        if (!alive) return;
        setWorkspaces(page.items);
        setWorkspaceId((cur) => cur || page.items[0]?.id || "");
      } catch (e) {
        props.onError(errText(e));
      }
    })();
    return () => {
      alive = false;
    };
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, []);

  const loadEntities = useCallback(async () => {
    if (!workspaceId) return;
    setLoading(true);
    try {
      const page = await listEntities(workspaceId, entityType.key);
      setEntities(page.items);
    } catch (e) {
      props.onError(errText(e));
    } finally {
      setLoading(false);
    }
  }, [workspaceId, entityType.key, props.onError]);

  useEffect(() => {
    void loadEntities();
  }, [loadEntities]);

  const attrColumns = useMemo(() => entityType.attributes.slice(0, 6), [entityType.attributes]);

  const fmt = (v: unknown): string => {
    if (v === null || v === undefined || v === "") return "-";
    if (Array.isArray(v)) return v.map((x) => String(x)).join(", ");
    if (typeof v === "object") return JSON.stringify(v);
    return String(v);
  };

  return (
    <Card className="p-4">
      <div className="mb-3 flex flex-wrap items-center gap-3">
        <h2 className="text-base font-semibold text-slate-100">
          Instances: <span className="font-mono text-indigo-300">{entityType.key}</span>
        </h2>
        <span className="flex items-center gap-2">
          <span className="text-sm text-slate-400">Workspace</span>
          <Select className="w-52" value={workspaceId} onChange={(e) => setWorkspaceId(e.target.value)}>
            {workspaces.map((w) => (
              <option key={w.id} value={w.id}>{w.name}</option>
            ))}
          </Select>
        </span>
        <span className="ml-auto flex gap-2">
          <Button size="sm" variant="ghost" onClick={() => void loadEntities()}>Refresh</Button>
          <Button size="sm" onClick={() => setShowCreate(true)} disabled={!workspaceId}>
            Create instance
          </Button>
        </span>
      </div>

      {loading ? (
        <div className="flex items-center gap-2 p-2 text-sm text-slate-400">
          <Spinner label="" /> Loading instances...
        </div>
      ) : entities.length === 0 ? (
        <EmptyState
          title="No instances"
          description={`No entities of type "${entityType.key}" in this workspace yet.`}
        />
      ) : (
        <ScrollRegion label="Entity instances" className="overflow-x-auto">
          <table className="w-full min-w-[720px] text-sm">
            <thead>
              <tr className="border-b border-slate-800 text-left text-xs uppercase tracking-wide text-slate-500">
                <th className="py-1 pr-3 font-medium">Title</th>
                <th className="py-1 pr-3 font-medium">Status</th>
                {attrColumns.map((a) => (
                  <th key={a.key} className="py-1 pr-3 font-medium">{a.label}</th>
                ))}
              </tr>
            </thead>
            <tbody>
              {entities.map((e) => (
                <tr key={e.id} className="border-b border-slate-900">
                  <td className="py-1.5 pr-3 text-slate-200">{e.title}</td>
                  <td className="py-1.5 pr-3 text-slate-400">{e.status ?? "-"}</td>
                  {attrColumns.map((a) => (
                    <td key={a.key} className="max-w-[220px] truncate py-1.5 pr-3 text-slate-300">
                      {fmt(e.attributes?.[a.key])}
                    </td>
                  ))}
                </tr>
              ))}
            </tbody>
          </table>
        </ScrollRegion>
      )}

      {showCreate ? (
        <CreateEntityDialog
          entityType={entityType}
          workspaceId={workspaceId}
          onClose={() => setShowCreate(false)}
          onCreated={async (msg) => {
            setShowCreate(false);
            props.onNotice(msg);
            await loadEntities();
          }}
        />
      ) : null}
    </Card>
  );
}

// ---------------------------------------------------------------- dynamic form

interface ControlA11y {
  id?: string;
  invalid?: boolean;
  describedBy?: string;
}

function controlFor(
  attr: AttributeDef,
  value: unknown,
  onChange: (v: unknown) => void,
  a11y: ControlA11y = {},
): React.ReactNode {
  const shared = {
    id: a11y.id,
    "aria-invalid": a11y.invalid || undefined,
    "aria-describedby": a11y.describedBy,
  };
  switch (attr.type) {
    case "long_text":
    case "rich_text":
      return (
        <Textarea {...shared} rows={3} value={typeof value === "string" ? value : ""} onChange={(e) => onChange(e.target.value)} />
      );
    case "boolean":
      return (
        <input {...shared} type="checkbox" checked={value === true} onChange={(e) => onChange(e.target.checked)} className="mt-1" />
      );
    case "single_select":
      return (
        <Select {...shared} value={typeof value === "string" ? value : ""} onChange={(e) => onChange(e.target.value)}>
          <option value="">select...</option>
          {(attr.options ?? []).map((o) => (
            <option key={o.value} value={o.value}>{o.label}</option>
          ))}
        </Select>
      );
    case "multi_select": {
      const arr = Array.isArray(value) ? value.map(String) : [];
      return (
        <div {...shared} tabIndex={-1} className="flex flex-wrap gap-3 pt-1">
          {(attr.options ?? []).map((o) => (
            <label key={o.value} className="flex items-center gap-1.5 text-sm text-slate-300">
              <input
                type="checkbox"
                checked={arr.includes(o.value)}
                onChange={(e) =>
                  onChange(e.target.checked ? [...arr, o.value] : arr.filter((v) => v !== o.value))
                }
              />
              {o.label}
            </label>
          ))}
          {(attr.options ?? []).length === 0 ? (
            <span className="text-xs text-slate-500">No options configured on the attribute.</span>
          ) : null}
        </div>
      );
    }
    case "integer":
    case "decimal":
    case "rating":
    case "currency":
    case "duration":
      return (
        <Input
          {...shared}
          type="number"
          value={value === undefined || value === null || value === "" ? "" : String(value)}
          onChange={(e) => onChange(e.target.value === "" ? undefined : Number(e.target.value))}
        />
      );
    case "date":
      return (
        <Input
          {...shared}
          type="date"
          value={typeof value === "string" ? value.slice(0, 10) : ""}
          onChange={(e) => onChange(e.target.value)}
        />
      );
    case "datetime":
      return (
        <Input
          {...shared}
          type="datetime-local"
          value={typeof value === "string" ? value.slice(0, 16) : ""}
          onChange={(e) => onChange(e.target.value)}
        />
      );
    case "json":
      return (
        <Textarea
          {...shared}
          rows={3}
          className="font-mono"
          placeholder='{"key": "value"}'
          value={typeof value === "string" ? value : value ? JSON.stringify(value) : ""}
          onChange={(e) => onChange(e.target.value)}
        />
      );
    default:
      // text, url, email, phone, user/agent/entity references, file, formula
      return (
        <Input
          {...shared}
          type={attr.type === "email" ? "email" : attr.type === "url" ? "url" : "text"}
          value={typeof value === "string" ? value : ""}
          onChange={(e) => onChange(e.target.value)}
        />
      );
  }
}

/** Exported for the focused accessibility tests. */
export function CreateEntityDialog(props: {
  entityType: EntityTypeLocal;
  workspaceId: string;
  onClose: () => void;
  onCreated: (msg: string) => void | Promise<void>;
}) {
  const { entityType } = props;
  const [title, setTitle] = useState("");
  const [values, setValues] = useState<Record<string, unknown>>({});
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [invalidKey, setInvalidKey] = useState<string | null>(null);
  const errorId = useId();
  const titleRef = useRef<HTMLInputElement>(null);

  // Editing a field clears its invalid state immediately.
  const setValue = (key: string, v: unknown) => {
    setValues((cur) => ({ ...cur, [key]: v }));
    setInvalidKey((cur) => (cur === key ? null : cur));
  };

  const focusControl = (key: string) => {
    if (key === "title") titleRef.current?.focus();
    else document.getElementById(`entity-attr-${key}`)?.focus();
  };

  const submit = async () => {
    if (!title.trim()) {
      setError("Title is required.");
      setInvalidKey("title");
      focusControl("title");
      return;
    }
    // Validate required attributes and assemble the attributes object.
    const attributes: Record<string, unknown> = {};
    for (const a of entityType.attributes) {
      const v = values[a.key];
      const isEmpty =
        v === undefined || v === null || v === "" || (Array.isArray(v) && v.length === 0);
      if (a.required && isEmpty) {
        setError(`Attribute "${a.label}" is required.`);
        setInvalidKey(a.key);
        focusControl(a.key);
        return;
      }
      if (isEmpty) continue;
      if (a.type === "json") {
        try {
          attributes[a.key] = JSON.parse(String(v));
        } catch {
          setError(`Attribute "${a.label}" must be valid JSON.`);
          setInvalidKey(a.key);
          focusControl(a.key);
          return;
        }
      } else {
        attributes[a.key] = v;
      }
    }
    setBusy(true);
    setError(null);
    setInvalidKey(null);
    try {
      await rawCall("POST", "/entities", {
        workspace_id: props.workspaceId,
        type_key: entityType.key,
        title: title.trim(),
        attributes,
      });
      await props.onCreated(`Instance "${title.trim()}" created.`);
    } catch (e) {
      setError(errText(e));
    } finally {
      setBusy(false);
    }
  };

  return (
    <Dialog open onClose={props.onClose} title={`New ${entityType.name}`}>
      <div className="space-y-3">
        {error ? (
          <div id={errorId} role="alert" className="mb-3 rounded border border-red-800 bg-red-950/60 px-3 py-2 text-sm text-red-200">
            {error}
          </div>
        ) : null}
        <Field label="Title">
          <Input
            id="entity-instance-title"
            ref={titleRef}
            aria-invalid={invalidKey === "title" ? true : undefined}
            aria-describedby={invalidKey === "title" ? errorId : undefined}
            value={title}
            onChange={(e) => {
              setTitle(e.target.value);
              setInvalidKey((cur) => (cur === "title" ? null : cur));
            }}
          />
        </Field>
        {entityType.attributes.length === 0 ? (
          <p className="text-sm text-slate-500">This type has no attributes.</p>
        ) : (
          entityType.attributes.map((a) => (
            <Field key={a.key} label={a.label + (a.required ? " *" : "")} hint={a.type}>
              {controlFor(a, values[a.key], (v) => setValue(a.key, v), {
                id: `entity-attr-${a.key}`,
                invalid: invalidKey === a.key,
                describedBy: invalidKey === a.key ? errorId : undefined,
              })}
            </Field>
          ))
        )}
        <div className="flex justify-end gap-2 border-t border-slate-800 pt-3">
          <Button variant="outline" onClick={props.onClose}>Cancel</Button>
          <Button onClick={() => void submit()} disabled={busy}>Create</Button>
        </div>
      </div>
    </Dialog>
  );
}

// ---------------------------------------------------------------- create type

function CreateTypeDialog(props: {
  onClose: () => void;
  onCreated: (key: string, msg: string) => void | Promise<void>;
}) {
  const [key, setKey] = useState("");
  const errorId = useId();
  const [name, setName] = useState("");
  const [description, setDescription] = useState("");
  const [hierarchyBound, setHierarchyBound] = useState(false);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);

  const submit = async () => {
    if (!key.trim() || !name.trim()) {
      setError("Key and name are required.");
      return;
    }
    setBusy(true);
    setError(null);
    try {
      await rawCall("POST", "/entity-types", {
        key: key.trim(),
        name: name.trim(),
        description: description.trim(),
        is_hierarchy_bound: hierarchyBound,
        attributes: [],
      });
      await props.onCreated(key.trim(), `Entity type "${name.trim()}" created.`);
    } catch (e) {
      setError(errText(e));
    } finally {
      setBusy(false);
    }
  };

  return (
    <Dialog open onClose={props.onClose} title="New entity type">
      <div className="space-y-3">
        {error ? <Banner id={errorId} kind="error" text={error} /> : null}
        <Field label="Key (stable identifier)">
          <Input value={key} onChange={(e) => setKey(e.target.value)} placeholder="risk_register_item" />
        </Field>
        <Field label="Name">
          <Input value={name} onChange={(e) => setName(e.target.value)} />
        </Field>
        <Field label="Description">
          <Textarea rows={2} value={description} onChange={(e) => setDescription(e.target.value)} />
        </Field>
        <label className="flex items-center gap-2 text-sm text-slate-300">
          <input type="checkbox" checked={hierarchyBound} onChange={(e) => setHierarchyBound(e.target.checked)} />
          Bound to hierarchy nodes (instances attach to tree positions)
        </label>
        <div className="flex justify-end gap-2 border-t border-slate-800 pt-3">
          <Button variant="outline" onClick={props.onClose}>Cancel</Button>
          <Button onClick={() => void submit()} disabled={busy}>Create</Button>
        </div>
      </div>
    </Dialog>
  );
}
