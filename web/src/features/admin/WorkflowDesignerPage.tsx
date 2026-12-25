/**
 * WorkflowDesignerPage — visual editor for workflow configurations.
 *
 * Same configuration lifecycle as the hierarchy designer (domain=workflow):
 * list definitions, edit a local document copy, save draft, validate,
 * publish, inspect versions and the effective document. States render as
 * colored cards; transitions render as a table with a simple guard editor
 * (guard types are the declarative, interpreted kinds from PRD 12.3).
 *
 * lib/api usage: listConfigs, getConfigEffective and publishConfig are typed
 * helpers. Draft update, versions, validate and create go through a local
 * rawCall() mirroring the client conventions (bearer token from storage,
 * /api/v1 base, {data} envelope unwrapping) because the scaffold client has
 * no typed helpers for them and no generic `api` export.
 */
import { useCallback, useEffect, useId, useMemo, useState } from "react";
import { getConfigEffective, getToken, listConfigs, publishConfig } from "@/lib/api";
import type { ConfigDefinition, ConfigVersion } from "@/lib/api";
import { Badge } from "@/components/ui/Badge";
import { Button } from "@/components/ui/Button";
import { Card } from "@/components/ui/Card";
import { Dialog } from "@/components/ui/Dialog";
import { EmptyState } from "@/components/ui/EmptyState";
import { Input } from "@/components/ui/Input";
import { Select } from "@/components/ui/Select";
import { Spinner } from "@/components/ui/Spinner";
import { formatDateTime, formatNumber } from "@/lib/format";
import { NeedsPermission, useMayAdminister } from "./tenantPermission";

// ---------------------------------------------------------------- helpers

type StateCategory = "open" | "active" | "done" | "cancelled";

interface WfState {
  key: string;
  label: string;
  description?: string;
  color: string;
  category: StateCategory;
  is_initial: boolean;
  is_terminal: boolean;
  sort_order: number;
}

interface WfGuard {
  type: string;
  field?: string;
}

interface WfTransition {
  key: string;
  from: string;
  to: string;
  label: string;
  guards: WfGuard[];
}

interface WorkflowDoc {
  name: string;
  description?: string;
  initial_state: string;
  states: WfState[];
  transitions: WfTransition[];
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

const CATEGORIES: StateCategory[] = ["open", "active", "done", "cancelled"];

const GUARD_TYPES = [
  "field_exists",
  "field_not_empty",
  "tag_present",
  "approval_count_met",
  "actor_is_assignee",
  "agent_artifact_present",
] as const;

const CATEGORY_COLOR: Record<StateCategory, string> = {
  open: "border-slate-600 bg-slate-800/60 text-slate-200",
  active: "border-indigo-700 bg-indigo-950/60 text-indigo-200",
  done: "border-emerald-700 bg-emerald-950/60 text-emerald-200",
  cancelled: "border-red-800 bg-red-950/50 text-red-200",
};

const PALETTE = ["#8e2a22", "#2c5677", "#3d6b4f", "#a8731f", "#a33226", "#5b3a6b", "#2f5d5a", "#6e644c"];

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

function asDocument(v: unknown): WorkflowDoc {
  const d = (v ?? {}) as Partial<WorkflowDoc>;
  return {
    ...d,
    name: d.name ?? "",
    description: d.description ?? "",
    initial_state: d.initial_state ?? "",
    states: Array.isArray(d.states) ? d.states : [],
    transitions: Array.isArray(d.transitions) ? d.transitions : [],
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

export default function WorkflowDesignerPage() {
  const [configs, setConfigs] = useState<ConfigDefinition[]>([]);
  const [selectedId, setSelectedId] = useState<string | null>(null);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState<string | null>(null);
  const [notice, setNotice] = useState<string | null>(null);

  const [doc, setDoc] = useState<WorkflowDoc | null>(null);
  const [savedDoc, setSavedDoc] = useState<WorkflowDoc | null>(null);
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
      const page = await listConfigs("workflow");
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
      setNotice("Workflow published.");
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
        <h1 className="text-sm font-bold uppercase tracking-[0.12em] text-slate-200">Workflow Designer</h1>
        <div className="ml-auto flex gap-2">
          {mayEdit ? (
            <Button variant="outline" onClick={() => setShowCreate(true)}>New workflow</Button>
          ) : null}
          <Button variant="ghost" onClick={() => void loadList()}>Reload</Button>
        </div>
      </div>

      {mayEdit ? null : <NeedsPermission action="Changing a workflow" permission="configure" />}
      {error ? <Banner kind="error" text={error} /> : null}
      {notice ? <Banner kind="notice" text={notice} /> : null}

      <div className="grid grid-cols-1 gap-4 lg:grid-cols-[minmax(260px,1fr)_3fr]">
        <Card className="min-w-0 p-3">
          <h2 className="mb-2 text-xs font-semibold uppercase tracking-wide text-slate-400">
            Workflows ({formatNumber(configs.length)})
          </h2>
          {loading ? (
            <div className="flex items-center gap-2 p-2 text-sm text-slate-400">
              <Spinner label="" /> Loading...
            </div>
          ) : configs.length === 0 ? (
            <EmptyState title="No workflows" description="Create the first workflow definition." />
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

        <Card className="min-w-0 p-4">
          {!selected ? (
            <EmptyState title="Select a workflow" description="Pick a workflow on the left, or create a new one." />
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
                      <Button size="sm" variant="outline" onClick={() => void saveDraft()} disabled={busy || !doc}>Save draft</Button>
                    </>
                  ) : null}
                  <Button size="sm" variant="outline" onClick={() => void runValidate()} disabled={busy}>Validate</Button>
                  {mayEdit ? (
                    <Button size="sm" onClick={() => void publish()} disabled={busy}>Publish</Button>
                  ) : null}
                </span>
              </div>

              {tab === "editor" && doc ? <fieldset disabled={!mayEdit} className="min-w-0"><EditorTab doc={doc} onChange={setDoc} /></fieldset> : null}
              {tab === "versions" ? <VersionsTab versions={versions} /> : null}
              {tab === "effective" ? <EffectiveTab effective={effective} /> : null}
              {tab === "validation" ? <IssuesTab issues={issues} /> : null}
            </>
          )}
        </Card>
      </div>

      {showCreate ? (
        <CreateWorkflowDialog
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

// ---------------------------------------------------------------- editor tab

function EditorTab(props: { doc: WorkflowDoc; onChange: (d: WorkflowDoc) => void }) {
  const { doc, onChange } = props;
  const [sKey, setSKey] = useState("");
  const [sLabel, setSLabel] = useState("");
  const [sColor, setSColor] = useState(PALETTE[0]);
  const [sCategory, setSCategory] = useState<StateCategory>("open");
  const [sInitial, setSInitial] = useState(false);
  const [sTerminal, setSTerminal] = useState(false);
  const [tFrom, setTFrom] = useState("");
  const [tTo, setTTo] = useState("");
  const [tLabel, setTLabel] = useState("");

  const stateKeys = doc.states.map((s) => s.key);

  const addState = () => {
    const key = sKey.trim();
    if (!key || !sLabel.trim()) return;
    if (doc.states.some((s) => s.key === key)) return;
    const nextState: WfState = {
      key,
      label: sLabel.trim(),
      color: sColor,
      category: sCategory,
      is_initial: sInitial,
      is_terminal: sTerminal,
      sort_order: doc.states.length,
    };
    const states = sInitial ? doc.states.map((s) => ({ ...s, is_initial: false })) : doc.states;
    onChange({
      ...doc,
      states: [...states, nextState],
      initial_state: sInitial ? key : doc.initial_state || key,
    });
    setSKey("");
    setSLabel("");
    setSInitial(false);
    setSTerminal(false);
    setSColor(PALETTE[(doc.states.length + 1) % PALETTE.length]);
  };

  const patchState = (idx: number, patch: Partial<WfState>) => {
    const states = doc.states.map((s, i) => (i === idx ? { ...s, ...patch } : s));
    if (patch.is_initial) {
      for (const s of states) s.is_initial = s.key === states[idx]?.key;
      onChange({ ...doc, states, initial_state: states[idx]?.key ?? doc.initial_state });
      return;
    }
    onChange({ ...doc, states });
  };

  const addTransition = () => {
    if (!tFrom || !tTo || tFrom === tTo) return;
    const key = `${tFrom}_to_${tTo}`;
    if (doc.transitions.some((t) => t.key === key)) return;
    onChange({
      ...doc,
      transitions: [
        ...doc.transitions,
        { key, from: tFrom, to: tTo, label: tLabel.trim() || key, guards: [] },
      ],
    });
    setTFrom("");
    setTTo("");
    setTLabel("");
  };

  const patchTransition = (idx: number, patch: Partial<WfTransition>) => {
    const transitions = doc.transitions.map((t, i) => {
      if (i !== idx) return t;
      const merged = { ...t, ...patch };
      // Agents and rules use the key, so only another route generates a new one.
      if (patch.from || patch.to) merged.key = `${merged.from}_to_${merged.to}`;
      return merged;
    });
    onChange({ ...doc, transitions });
  };

  return (
    <div className="space-y-4">
      <div className="grid grid-cols-1 gap-3 md:grid-cols-2">
        <Field label="Workflow name (document)">
          <Input value={doc.name} onChange={(e) => onChange({ ...doc, name: e.target.value })} />
        </Field>
        <Field label="Initial state">
          <Select
            value={doc.initial_state}
            onChange={(e) => onChange({ ...doc, initial_state: e.target.value })}
          >
            {stateKeys.map((k) => (
              <option key={k} value={k}>{k}</option>
            ))}
          </Select>
        </Field>
      </div>

      <section>
        <h3 className="mb-2 text-xs font-semibold uppercase tracking-wide text-slate-400">States</h3>
        <div className="mb-3 flex flex-wrap gap-2">
          {doc.states.map((s, i) => (
            <div key={s.key} className={"w-44 rounded border p-2 " + CATEGORY_COLOR[s.category]}>
              <div className="flex items-center gap-2">
                <span
                  className="h-3 w-3 shrink-0 rounded-full border border-slate-600"
                  style={{ backgroundColor: s.color }}
                />
                <span className="truncate font-medium">{s.label}</span>
                <button
                  type="button"
                  className="ml-auto inline-flex min-h-6 min-w-6 items-center justify-center text-xs text-red-400 hover:text-red-300"
                  onClick={() =>
                    onChange({
                      ...doc,
                      states: doc.states.filter((_, idx) => idx !== i),
                      transitions: doc.transitions.filter((t) => t.from !== s.key && t.to !== s.key),
                    })
                  }
                  title="Remove state and its transitions"
                >
                  x
                </button>
              </div>
              <div className="mt-0.5 font-mono text-xs text-slate-400">{s.key}</div>
              <div className="mt-1 flex flex-wrap items-center gap-1 text-[11px]">
                <Select
                  aria-label={`Category for state ${s.label}`}
                  className="h-6 w-28 py-0 text-xs"
                  value={s.category}
                  onChange={(e) => patchState(i, { category: e.target.value as StateCategory })}
                >
                  {CATEGORIES.map((c) => (
                    <option key={c} value={c}>{c}</option>
                  ))}
                </Select>
                <input
                  type="color"
                  aria-label={`Color for state ${s.label}`}
                  className="h-6 w-8 cursor-pointer rounded border border-slate-700 bg-transparent"
                  value={s.color}
                  onChange={(e) => patchState(i, { color: e.target.value })}
                  title="State color"
                />
              </div>
              <div className="mt-1 flex gap-2 text-[11px] text-slate-300">
                <label className="flex items-center gap-1">
                  <input
                    type="checkbox"
                    checked={s.is_initial}
                    onChange={(e) => patchState(i, { is_initial: e.target.checked })}
                  />
                  initial
                </label>
                <label className="flex items-center gap-1">
                  <input
                    type="checkbox"
                    checked={s.is_terminal}
                    onChange={(e) => patchState(i, { is_terminal: e.target.checked })}
                  />
                  terminal
                </label>
              </div>
            </div>
          ))}
        </div>
        <div className="flex flex-wrap items-end gap-2 rounded border border-slate-800 bg-slate-950/60 p-2">
          <Field label="Key">
            <Input className="w-36" value={sKey} onChange={(e) => setSKey(e.target.value)} placeholder="in_progress" />
          </Field>
          <Field label="Label">
            <Input className="w-36" value={sLabel} onChange={(e) => setSLabel(e.target.value)} placeholder="In Progress" />
          </Field>
          <Field label="Color">
            <input
              type="color"
              className="h-8 w-12 cursor-pointer rounded border border-slate-700 bg-transparent"
              value={sColor}
              onChange={(e) => setSColor(e.target.value)}
            />
          </Field>
          <Field label="Category">
            <Select className="w-32" value={sCategory} onChange={(e) => setSCategory(e.target.value as StateCategory)}>
              {CATEGORIES.map((c) => (
                <option key={c} value={c}>{c}</option>
              ))}
            </Select>
          </Field>
          <label className="flex items-center gap-1.5 pb-2 text-sm text-slate-300">
            <input type="checkbox" checked={sInitial} onChange={(e) => setSInitial(e.target.checked)} />
            initial
          </label>
          <label className="flex items-center gap-1.5 pb-2 text-sm text-slate-300">
            <input type="checkbox" checked={sTerminal} onChange={(e) => setSTerminal(e.target.checked)} />
            terminal
          </label>
          <Button size="sm" onClick={addState}>Add state</Button>
        </div>
      </section>

      <section>
        <h3 className="mb-2 text-xs font-semibold uppercase tracking-wide text-slate-400">Transitions</h3>
        {doc.transitions.length === 0 ? (
          <p className="mb-2 text-sm text-slate-500">No transitions defined yet.</p>
        ) : (
          <div className="overflow-x-auto">
          <table className="mb-3 w-full text-sm">
            <thead>
              <tr className="border-b border-slate-800 text-left text-xs uppercase tracking-wide text-slate-500">
                <th className="py-1 pr-3 font-medium">From</th>
                <th className="py-1 pr-3 font-medium">To</th>
                <th className="py-1 pr-3 font-medium">Label</th>
                <th className="py-1 pr-3 font-medium">Key (auto)</th>
                <th className="py-1 font-medium">Guards</th>
              </tr>
            </thead>
            <tbody>
              {doc.transitions.map((t, i) => (
                <tr key={`${t.from}-${t.to}-${i}`} className="border-b border-slate-900 align-top">
                  <td className="py-1.5 pr-3">
                    <Select
                      aria-label={`Transition ${i + 1} from state`}
                      className="w-32"
                      value={t.from}
                      onChange={(e) => patchTransition(i, { from: e.target.value })}
                    >
                      {stateKeys.map((k) => (
                        <option key={k} value={k}>{k}</option>
                      ))}
                    </Select>
                  </td>
                  <td className="py-1.5 pr-3">
                    <Select
                      aria-label={`Transition ${i + 1} to state`}
                      className="w-32"
                      value={t.to}
                      onChange={(e) => patchTransition(i, { to: e.target.value })}
                    >
                      {stateKeys.map((k) => (
                        <option key={k} value={k}>{k}</option>
                      ))}
                    </Select>
                  </td>
                  <td className="py-1.5 pr-3">
                    <Input
                      aria-label={`Transition ${i + 1} label`}
                      className="w-40"
                      value={t.label}
                      onChange={(e) => patchTransition(i, { label: e.target.value })}
                    />
                  </td>
                  <td className="py-1.5 pr-3 font-mono text-xs text-slate-400">{t.key}</td>
                  <td className="py-1.5">
                    <GuardsEditor guards={t.guards} prefix={`Transition ${i + 1}`} onChange={(guards) => patchTransition(i, { guards })} />
                    <button
                      type="button"
                      className="ml-2 inline-flex min-h-6 min-w-6 items-center justify-center text-xs text-red-400 hover:text-red-300"
                      onClick={() =>
                        onChange({ ...doc, transitions: doc.transitions.filter((_, idx) => idx !== i) })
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
          <Field label="From">
            <Select className="w-36" value={tFrom} onChange={(e) => setTFrom(e.target.value)}>
              <option value="">select...</option>
              {stateKeys.map((k) => (
                <option key={k} value={k}>{k}</option>
              ))}
            </Select>
          </Field>
          <Field label="To">
            <Select className="w-36" value={tTo} onChange={(e) => setTTo(e.target.value)}>
              <option value="">select...</option>
              {stateKeys.map((k) => (
                <option key={k} value={k}>{k}</option>
              ))}
            </Select>
          </Field>
          <Field label="Label">
            <Input className="w-40" value={tLabel} onChange={(e) => setTLabel(e.target.value)} placeholder="Start work" />
          </Field>
          <Button size="sm" onClick={addTransition}>Add transition</Button>
        </div>
      </section>
    </div>
  );
}

export function GuardsEditor(props: { guards: WfGuard[]; prefix: string; onChange: (g: WfGuard[]) => void }) {
  const { guards = [], onChange, prefix } = props;
  return (
    <div className="space-y-1">
      {guards.map((g, i) => (
        <div key={i} className="flex items-center gap-1">
          <Select
            aria-label={`${prefix} guard ${i + 1} type`}
            className="h-6 w-40 py-0 text-xs"
            value={g.type}
            onChange={(e) => {
              const next = [...guards];
              next[i] = { ...g, type: e.target.value };
              onChange(next);
            }}
          >
            {GUARD_TYPES.map((gt) => (
              <option key={gt} value={gt}>{gt}</option>
            ))}
          </Select>
          <Input
            aria-label={`${prefix} guard ${i + 1} field`}
            className="h-6 w-32 py-0 text-xs"
            placeholder="field"
            value={g.field ?? ""}
            onChange={(e) => {
              const next = [...guards];
              next[i] = { ...g, field: e.target.value };
              onChange(next);
            }}
          />
          <button
            type="button"
            aria-label={`Remove ${prefix} guard ${i + 1}`}
            className="inline-flex min-h-6 min-w-6 items-center justify-center text-xs text-red-400 hover:text-red-300"
            onClick={() => onChange(guards.filter((_, idx) => idx !== i))}
          >
            x
          </button>
        </div>
      ))}
      <button
        type="button"
        className="inline-flex min-h-6 items-center text-xs text-indigo-300 hover:text-indigo-200"
        onClick={() => onChange([...guards, { type: "field_not_empty", field: "" }])}
      >
        + guard
      </button>
    </div>
  );
}

// ---------------------------------------------------------------- shared tabs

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
              <td className="py-1.5 pr-3"><Badge className="normal-case">{v.status}</Badge></td>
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
  return (
    <div className="space-y-3">
      <div>
        <h3 className="mb-1 text-xs font-semibold uppercase tracking-wide text-slate-400">
          Inheritance chain
        </h3>
        {(props.effective.inheritance_chain ?? []).length === 0 ? (
          <p className="text-sm text-slate-500">Standalone definition (no parent).</p>
        ) : (
          <ol className="list-inside list-decimal space-y-0.5 text-xs text-slate-300">
            {(props.effective.inheritance_chain ?? []).map((c, i) => (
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

function CreateWorkflowDialog(props: {
  onClose: () => void;
  onCreated: (id: string, msg: string) => void | Promise<void>;
}) {
  const [key, setKey] = useState("");
  const errorId = useId();
  const [name, setName] = useState("");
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
      const document: WorkflowDoc = {
        name: name.trim(),
        initial_state: "todo",
        states: [
          {
            key: "todo",
            label: "To Do",
            color: PALETTE[0],
            category: "open",
            is_initial: true,
            is_terminal: false,
            sort_order: 0,
          },
          {
            key: "done",
            label: "Done",
            color: PALETTE[2],
            category: "done",
            is_initial: false,
            is_terminal: true,
            sort_order: 1,
          },
        ],
        transitions: [{ key: "todo_to_done", from: "todo", to: "done", label: "Complete", guards: [] }],
      };
      const res = await rawCall<{ id: string }>("POST", "/configurations", {
        domain: "workflow",
        key: key.trim(),
        name: name.trim(),
        description: "",
        document,
        change_summary: "initial draft",
      });
      await props.onCreated(res.id, `Workflow "${name.trim()}" created as draft.`);
    } catch (e) {
      setError(errText(e));
    } finally {
      setBusy(false);
    }
  };

  return (
    <Dialog open onClose={props.onClose} title="New workflow">
      <div className="space-y-3">
        {error ? <Banner id={errorId} kind="error" text={error} /> : null}
        <Field label="Key (stable identifier)">
          <Input value={key} onChange={(e) => setKey(e.target.value)} placeholder="software_dev" />
        </Field>
        <Field label="Name">
          <Input value={name} onChange={(e) => setName(e.target.value)} placeholder="Software Development" />
        </Field>
        <p className="text-xs text-slate-500">
          The draft starts with a minimal todo-done flow; edit states and transitions after creation.
        </p>
        <div className="flex justify-end gap-2 border-t border-slate-800 pt-3">
          <Button variant="outline" onClick={props.onClose}>Cancel</Button>
          <Button onClick={() => void submit()} disabled={busy}>Create</Button>
        </div>
      </div>
    </Dialog>
  );
}
