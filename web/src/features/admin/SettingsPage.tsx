/**
 * SettingsPage — tenant settings.
 *
 * Terminology editor (internal -> display labels for task/board/project/
 * team/workspace/assignee/status) saved via PUT /tenants/{id} with
 * config.terminology (tenant id from getMe). Formatting locale: saved the same
 * way as config.locale and applied without a reload. Members management: human
 * identities (GET /identities?type=human), create user
 * (POST /identities), memberships editor (list/grant/revoke) and
 * credential list with revoke. API keys: create an api_key credential for
 * the current identity; the plaintext secret is shown once.
 *
 * Raw `api` calls: tenant read/update, identity creation, credential
 * list/create/revoke, membership grant — bodies not covered by the shared
 * typed contracts. `unwrap()` normalizes payload-or-envelope responses.
 * getMe, listIdentities({type}), listMemberships and revokeMembership use
 * typed helpers.
 */
import { useCallback, useEffect, useId, useState } from "react";
import { api, getMe, listIdentities, listMemberships, revokeMembership, versionConflictDetails } from "@/lib/api";
import { requestTour } from "@/features/shell/useTour";
import { ThemePreferenceField } from "@/features/shell/ThemeToggle";
import { formatDateTime, formatNumber } from "@/lib/format";
import { normalizeLocale, setLocale, useLocale } from "@/lib/locale";
import type { Identity, Membership } from "@/lib/api";
import {
  Badge,
  Button,
  Card,
  Dialog,
  EmptyState,
  Input,
  Select,
  Spinner,
} from "@/components/ui";
import { SaveConflictDialog } from "./SaveConflictDialog";
import { conflictRows, type FieldTexts } from "./saveConflict";
import { NeedsPermission, useMayAdminister } from "./tenantPermission";

// ---------------------------------------------------------------- helpers

const TERMS = ["task", "board", "project", "team", "workspace", "assignee", "status"] as const;

interface TenantConfig {
  terminology?: Record<string, string>;
  locale?: string;
  timezone?: string;
  features?: Record<string, boolean>;
}

/** One save on this page: the labels that were edited, or the locale. */
interface ConfigEdit {
  terminology?: Record<string, string>;
  locale?: string;
  message: string;
}

interface TenantLocal {
  id: string;
  name: string;
  slug: string;
  description?: string;
  config: TenantConfig;
  version?: number;
}

interface CredentialLocal {
  id: string;
  type: string;
  name: string;
  prefix?: string;
  status: string;
  created_at?: string;
}

interface CreateCredentialResult {
  credential: CredentialLocal;
  secret: string;
}

interface MembershipGrant {
  identity_id: string;
  resource_type: string;
  resource_id?: string;
  workspace_id?: string;
  role_keys: string[];
}

const RESOURCE_TYPES = ["tenant", "workspace", "hierarchy_node", "board"];

const ROLE_KEYS_FALLBACK = ["tenant_admin", "workspace_admin", "member", "viewer", "agent_worker", "agent_coordinator"];

/** Normalize a raw client response (payload or {data, meta} envelope). */
function unwrap<T>(res: unknown): T {
  if (
    res !== null &&
    typeof res === "object" &&
    !Array.isArray(res) &&
    "data" in (res as Record<string, unknown>)
  ) {
    return (res as { data: T }).data;
  }
  return res as T;
}

/** The labels in `draft` that differ from the ones this page loaded. */
function editedTerms(draft: Record<string, string>, loaded: Record<string, string> = {}): Record<string, string> {
  return Object.fromEntries(Object.entries(draft).filter(([term, label]) => label !== (loaded[term] ?? "")));
}

/** The PUT replaces the whole config, so an edit is put on top of a stored one. */
function applyEdit(config: TenantConfig = {}, { terminology, locale }: ConfigEdit): TenantConfig {
  return {
    ...config,
    ...(terminology ? { terminology: { ...config.terminology, ...terminology } } : {}),
    ...(locale === undefined ? {} : { locale }),
  };
}

function tenantTexts(tenant: TenantLocal, config: TenantConfig = tenant.config ?? {}): FieldTexts {
  return {
    Name: tenant.name,
    Description: tenant.description ?? "",
    ...Object.fromEntries(Object.entries(config.terminology ?? {}).map(([term, label]) => [`Label for ${term}`, label])),
    Locale: config.locale ?? "",
    Timezone: config.timezone ?? "",
    ...Object.fromEntries(Object.entries(config.features ?? {}).map(([key, on]) => [`Feature ${key}`, on ? "on" : "off"])),
  };
}

function errText(e: unknown): string {
  if (e instanceof Error) return e.message;
  if (e && typeof e === "object" && "message" in e) return String((e as { message: unknown }).message);
  return String(e);
}

function Banner({ kind, text, id }: { kind: "error" | "notice"; text: string; id?: string }) {
  return (
    <div
      id={id}
      role={kind === "error" ? "alert" : "status"}
      className={
        "mb-3 rounded border px-3 py-2 text-sm " +
        (kind === "error"
          ? "border-red-800 bg-red-950/60 text-red-200"
          : "border-emerald-800 bg-emerald-950/60 text-emerald-200")
      }
    >
      {text}
    </div>
  );
}

function Field(props: { label: string; children: React.ReactNode; hint?: string }) {
  return (
    <label className="block">
      <span className="mb-1 block font-mono text-[10px] uppercase tracking-label text-slate-500">{props.label}</span>
      {props.children}
      {props.hint ? <span className="mt-1 block text-xs text-slate-500">{props.hint}</span> : null}
    </label>
  );
}

// ---------------------------------------------------------------- page

export default function SettingsPage() {
  const [tenant, setTenant] = useState<TenantLocal | null>(null);
  const [terminology, setTerminology] = useState<Record<string, string>>({});
  const [localeDraft, setLocaleDraft] = useState("");
  const [members, setMembers] = useState<Identity[]>([]);
  const [selectedMemberId, setSelectedMemberId] = useState<string | null>(null);
  const [loading, setLoading] = useState(true);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [notice, setNotice] = useState<string | null>(null);
  const [showCreateUser, setShowCreateUser] = useState(false);
  const [conflict, setConflict] = useState<{ edit: ConfigEdit; latest: TenantLocal } | null>(null);
  const mayConfigure = useMayAdminister("configure", "tenant");
  const mayAddUser = useMayAdminister("manage_permissions", "identity");

  const selectedMember = members.find((m) => m.id === selectedMemberId) ?? null;

  const loadTenantAndMembers = useCallback(async () => {
    setLoading(true);
    setError(null);
    try {
      const me = unwrap<{ identity: Identity; memberships: Membership[] }>(
        (await getMe()) as unknown,
      );
      const tenantId = me?.identity
        ? String((me.identity as unknown as Record<string, unknown>).tenant_id ?? "")
        : "";
      if (!tenantId) throw new Error("Could not resolve tenant from the current session.");
      const t = unwrap<TenantLocal>(await api.get(`/tenants/${tenantId}`));
      setTenant(t);
      setTerminology({ ...(t?.config?.terminology ?? {}) });
      setLocaleDraft(t?.config?.locale ?? "");
      const humans = unwrap<Identity[]>((await listIdentities({ type: "human" })) as unknown) ?? [];
      setMembers(humans);
      setSelectedMemberId((cur) => (cur && humans.some((h) => h.id === cur) ? cur : humans[0]?.id ?? null));
    } catch (e) {
      setError(errText(e));
    } finally {
      setLoading(false);
    }
  }, []);

  useEffect(() => {
    void loadTenantAndMembers();
  }, [loadTenantAndMembers]);

  // Save an edit on top of `base`. When someone else saved after `base` was
  // read, the server refuses: keep the form and ask what to do.
  const saveConfig = async (base: TenantLocal, edit: ConfigEdit) => {
    if (!tenant) return;
    setBusy(true);
    setError(null);
    setNotice(null);
    try {
      const saved = unwrap<TenantLocal>(
        await api.put(`/tenants/${tenant.id}`, {
          name: base.name,
          slug: base.slug,
          description: base.description ?? "",
          config: applyEdit(base.config, edit),
          expected_version: base.version,
        }),
      );
      // Show what is stored now, but keep edits that are not saved yet.
      const before = tenant.config ?? {};
      const config = saved.config ?? {};
      setTenant(saved);
      setTerminology((draft) => ({ ...config.terminology, ...editedTerms(draft, before.terminology) }));
      setLocaleDraft((draft) => (draft === (before.locale ?? "") ? (config.locale ?? "") : draft));
      setLocale(config.locale);
      setConflict(null);
      setNotice(edit.message);
    } catch (e) {
      try {
        if (!versionConflictDetails(e)) throw e;
        setConflict({ edit, latest: unwrap<TenantLocal>(await api.get(`/tenants/${tenant.id}`)) });
      } catch (failure) {
        setConflict(null);
        setError(errText(failure));
      }
    } finally {
      setBusy(false);
    }
  };

  const loadTheirs = (latest: TenantLocal) => {
    setTenant(latest);
    setTerminology({ ...latest.config?.terminology });
    setLocaleDraft(latest.config?.locale ?? "");
    setLocale(latest.config?.locale);
    setConflict(null);
  };

  const saveTerminology = () =>
    tenant &&
    saveConfig(tenant, {
      terminology: editedTerms(terminology, tenant.config?.terminology),
      message: "Terminology saved. Display labels update across the app.",
    });

  const saveLocale = () =>
    tenant &&
    saveConfig(tenant, {
      locale: normalizeLocale(localeDraft) ?? "",
      message: "Formatting locale saved. Dates and numbers update across the app.",
    });

  return (
    <div className="space-y-4 px-4 py-6 md:px-6">
      <div className="flex flex-wrap items-center gap-3 border-b border-slate-800 pb-2">
        <h1 className="text-sm font-bold uppercase tracking-[0.12em] text-slate-200">Settings</h1>
        {tenant ? (
          <span className="text-sm text-slate-400">
            Tenant <span className="font-mono text-slate-300">{tenant.name}</span> ({tenant.slug})
          </span>
        ) : null}
        <div className="ml-auto">
          <Button variant="ghost" onClick={() => void loadTenantAndMembers()}>Reload</Button>
        </div>
      </div>

      {error ? <Banner kind="error" text={error} /> : null}
      {notice ? <Banner kind="notice" text={notice} /> : null}

      {loading ? (
        <Card className="p-4">
          <div className="flex items-center gap-2 text-sm text-slate-400">
            <Spinner label="" /> Loading settings...
          </div>
        </Card>
      ) : (
        <div className="grid grid-cols-1 gap-4 xl:grid-cols-2">
          <TerminologyCard
            tenant={tenant}
            terminology={terminology}
            onChange={setTerminology}
            readOnly={!mayConfigure}
            onSave={() => void saveTerminology()}
            busy={busy}
          />

          <MembersCard
            members={members}
            selectedMemberId={selectedMemberId}
            onSelect={setSelectedMemberId}
            onCreateUser={mayAddUser ? () => setShowCreateUser(true) : undefined}
          />
        </div>
      )}

      {tenant && !loading ? (
        <LocaleCard readOnly={!mayConfigure} value={localeDraft} onChange={setLocaleDraft} onSave={() => void saveLocale()} busy={busy} />
      ) : null}

      <Card className="flex flex-wrap items-center gap-3 p-4">
        <div className="min-w-0">
          <h2 className="text-sm font-semibold text-slate-200">Appearance</h2>
          <p className="mt-0.5 text-xs text-slate-500">
            Light, dark, or follow the operating system. The choice is stored in this browser.
          </p>
        </div>
        <div className="ml-auto">
          <ThemePreferenceField />
        </div>
      </Card>

      <Card className="flex flex-wrap items-center gap-3 p-4">
        <div className="min-w-0">
          <h2 className="text-sm font-semibold text-slate-200">Keyboard tour</h2>
          <p className="mt-0.5 text-xs text-slate-500">
            Replay the first-run walkthrough of the command palette, quick add, board navigation,
            undo/redo and the shortcut cheat sheet.
          </p>
        </div>
        <Button className="ml-auto" variant="secondary" onClick={requestTour}>
          Replay tour
        </Button>
      </Card>

      {selectedMember ? (
        <div className="grid grid-cols-1 gap-4 xl:grid-cols-2">
          <MemberMembershipCard member={selectedMember} onError={setError} onNotice={setNotice} />
          <CredentialsCard member={selectedMember} onError={setError} onNotice={setNotice} />
        </div>
      ) : null}

      {conflict && tenant ? (
        <SaveConflictDialog
          what="tenant"
          rows={conflictRows(
            tenantTexts(tenant),
            tenantTexts(conflict.latest),
            tenantTexts(conflict.latest, applyEdit(conflict.latest.config, conflict.edit)),
          )}
          pending={busy}
          onReload={() => loadTheirs(conflict.latest)}
          onSaveAgain={() => void saveConfig(conflict.latest, conflict.edit)}
          onClose={() => setConflict(null)}
        />
      ) : null}

      {showCreateUser ? (
        <CreateUserDialog
          onClose={() => setShowCreateUser(false)}
          onCreated={async (msg) => {
            setShowCreateUser(false);
            setNotice(msg);
            await loadTenantAndMembers();
          }}
        />
      ) : null}
    </div>
  );
}

// ---------------------------------------------------------------- terminology

function TerminologyCard(props: {
  tenant: TenantLocal | null;
  terminology: Record<string, string>;
  onChange: (t: Record<string, string>) => void;
  readOnly: boolean;
  onSave: () => void;
  busy: boolean;
}) {
  return (
    <Card className="p-4">
      <h2 className="mb-1 text-sm font-semibold text-slate-100">Terminology</h2>
      <p className="mb-3 text-xs text-slate-500">
        Internal identifiers and API contracts stay stable; only display labels change (PRD 25.3).
      </p>
      {props.tenant ? (
        <div className="space-y-3">
          <div className="grid grid-cols-2 gap-3 md:grid-cols-4">
            {TERMS.map((t) => (
              <Field key={t} label={t}>
                <Input
                  readOnly={props.readOnly}
                  value={props.terminology[t] ?? ""}
                  placeholder={t.charAt(0).toUpperCase() + t.slice(1)}
                  onChange={(e) => props.onChange({ ...props.terminology, [t]: e.target.value })}
                />
              </Field>
            ))}
          </div>
          <div className="flex justify-end">
            {props.readOnly ? (
              <NeedsPermission action="Changing labels" permission="configure" />
            ) : (
              <Button onClick={props.onSave} disabled={props.busy}>Save terminology</Button>
            )}
          </div>
        </div>
      ) : (
        <p className="text-sm text-slate-500">Tenant unavailable.</p>
      )}
    </Card>
  );
}

// ---------------------------------------------------------------- formatting locale

const LOCALE_SUGGESTIONS = ["en-US", "en-GB", "de-DE", "fr-FR", "es-ES", "pt-BR", "ja-JP", "zh-CN"];

function LocaleCard(props: {
  value: string;
  onChange: (value: string) => void;
  readOnly: boolean;
  onSave: () => void | Promise<void>;
  busy: boolean;
}) {
  const active = useLocale();
  const listId = useId();
  const errorId = useId();
  const [sampleTime] = useState(() => new Date());
  const invalid = props.value.trim() !== "" && normalizeLocale(props.value) === null;
  return (
    <Card className="p-4">
      <h2 className="mb-1 text-sm font-semibold text-slate-100">Formatting locale</h2>
      <p className="mb-3 text-xs text-slate-500">
        How dates, times and numbers are written for everyone in this tenant. Text is not translated. Leave it
        empty to follow each person&apos;s browser.
      </p>
      <div className="flex flex-wrap items-end gap-3">
        <Field label="Locale">
          <Input
            className="w-48 font-mono"
            list={props.readOnly ? undefined : listId}
            readOnly={props.readOnly}
            value={props.value}
            placeholder="browser default"
            aria-invalid={invalid ? true : undefined}
            aria-describedby={invalid ? errorId : undefined}
            onChange={(e) => props.onChange(e.target.value)}
          />
        </Field>
        <datalist id={listId}>
          {LOCALE_SUGGESTIONS.map((tag) => (
            <option key={tag} value={tag} />
          ))}
        </datalist>
        {props.readOnly ? (
          <NeedsPermission action="Changing the locale" permission="configure" />
        ) : (
          <Button onClick={props.onSave} disabled={props.busy || invalid}>Save locale</Button>
        )}
        <p className="text-xs text-slate-400" data-testid="locale-sample">
          In use ({active ?? "browser default"}):{" "}
          <span className="font-mono text-slate-200">
            {formatDateTime(sampleTime)} · {formatNumber(1234567.89)}
          </span>
        </p>
      </div>
      {invalid ? (
        <p id={errorId} role="alert" className="mt-2 text-xs text-red-300">
          Not a locale this browser knows. Use a tag such as en-GB or de-DE.
        </p>
      ) : null}
    </Card>
  );
}

// ---------------------------------------------------------------- members

function MembersCard(props: {
  members: Identity[];
  selectedMemberId: string | null;
  onSelect: (id: string) => void;
  onCreateUser?: () => void;
}) {
  return (
    <Card className="p-4">
      <div className="mb-2 flex items-center gap-2">
        <h2 className="text-sm font-semibold text-slate-100">
          Members <span className="ml-1 font-mono text-[10px] uppercase tracking-label text-slate-500">{formatNumber(props.members.length)}</span>
        </h2>
        {props.onCreateUser ? (
          <Button size="sm" variant="secondary" className="ml-auto" onClick={props.onCreateUser}>
            Create user
          </Button>
        ) : null}
      </div>
      {props.onCreateUser ? null : <NeedsPermission action="Adding a user" permission="manage_permissions" />}
      {props.members.length === 0 ? (
        <EmptyState title="No human members" description={props.onCreateUser ? "Create the first user identity." : undefined} />
      ) : (
        <ul className="space-y-1">
          {props.members.map((m) => (
            <li key={m.id}>
              <button
                type="button"
                onClick={() => props.onSelect(m.id)}
                className={
                  "w-full rounded px-2 py-1.5 text-left " +
                  (m.id === props.selectedMemberId ? "bg-indigo-950/70 ring-1 ring-indigo-800" : "hover:bg-slate-900")
                }
              >
                <div className="flex items-center gap-2">
                  <span className="truncate text-sm text-slate-200">{m.display_name || m.username}</span>
                  <Badge className="ml-auto shrink-0">{m.status}</Badge>
                </div>
                <div className="mt-0.5 flex items-center gap-2 text-xs text-slate-500">
                  <span className="font-mono">@{m.username}</span>
                  {m.email ? <span className="ml-auto truncate">{m.email}</span> : null}
                </div>
              </button>
            </li>
          ))}
        </ul>
      )}
    </Card>
  );
}

function MemberMembershipCard(props: {
  member: Identity;
  onError: (msg: string) => void;
  onNotice: (msg: string) => void;
}) {
  const { member } = props;
  const [memberships, setMemberships] = useState<Membership[]>([]);
  const [roles, setRoles] = useState<string[]>(ROLE_KEYS_FALLBACK);
  const mayManage = useMayAdminister("manage_permissions", "membership");
  const [resourceType, setResourceType] = useState("tenant");
  const [resourceId, setResourceId] = useState("");
  const [selectedRoles, setSelectedRoles] = useState<Set<string>>(new Set(["member"]));
  const [busy, setBusy] = useState(false);
  const [loading, setLoading] = useState(false);

  const load = useCallback(async () => {
    setLoading(true);
    try {
      const list = unwrap<Membership[]>((await listMemberships({ identity_id: member.id })) as unknown) ?? [];
      setMemberships(list);
      try {
        const rls = unwrap<Array<Record<string, unknown>>>((await api.get("/roles")) as unknown) ?? [];
        if (rls.length > 0) setRoles(rls.map((r) => String(r.key ?? "")).filter(Boolean));
      } catch {
        /* fallback list already set */
      }
    } catch (e) {
      props.onError(errText(e));
    } finally {
      setLoading(false);
    }
  }, [member.id, props.onError]);

  useEffect(() => {
    void load();
  }, [load]);

  const toggleRole = (key: string) => {
    const next = new Set(selectedRoles);
    if (next.has(key)) next.delete(key);
    else next.add(key);
    setSelectedRoles(next);
  };

  const grant = async () => {
    if (selectedRoles.size === 0) {
      props.onError("Select at least one role.");
      return;
    }
    const needsResource = resourceType !== "tenant";
    if (needsResource && !resourceId.trim()) {
      props.onError(`resource_id is required for resource_type "${resourceType}".`);
      return;
    }
    const body: MembershipGrant = {
      identity_id: member.id,
      resource_type: resourceType,
      ...(needsResource ? { resource_id: resourceId.trim() } : {}),
      ...(resourceType === "workspace" ? { workspace_id: resourceId.trim() } : {}),
      role_keys: Array.from(selectedRoles),
    };
    setBusy(true);
    try {
      await api.post("/memberships", body);
      props.onNotice("Membership granted.");
      setResourceId("");
      await load();
    } catch (e) {
      props.onError(errText(e));
    } finally {
      setBusy(false);
    }
  };

  const revoke = async (m: Membership) => {
    setBusy(true);
    try {
      await revokeMembership(m.id);
      props.onNotice("Membership revoked.");
      await load();
    } catch (e) {
      props.onError(errText(e));
    } finally {
      setBusy(false);
    }
  };

  return (
    <Card className="p-4">
      <h2 className="mb-2 text-sm font-semibold text-slate-100">
        Memberships: {member.display_name || member.username}
      </h2>
      {loading ? (
        <div className="flex items-center gap-2 p-2 text-sm text-slate-400">
          <Spinner label="" /> Loading...
        </div>
      ) : memberships.length === 0 ? (
        <p className="mb-3 text-sm text-slate-500">No memberships yet.</p>
      ) : (
        <div className="overflow-x-auto">
        <table className="mb-3 w-full text-sm">
          <thead>
            <tr className="border-b border-slate-800 text-left text-xs uppercase tracking-wide text-slate-500">
              <th className="py-1 pr-3 font-medium">Resource</th>
              <th className="py-1 pr-3 font-medium">Resource ID</th>
              <th className="py-1 pr-3 font-medium">Roles</th>
              <th className="py-1 font-medium" />
            </tr>
          </thead>
          <tbody>
            {memberships.map((m) => (
              <tr key={m.id} className="border-b border-slate-900">
                <td className="py-1.5 pr-3"><Badge>{m.resource_type}</Badge></td>
                <td className="py-1.5 pr-3 font-mono text-xs text-slate-400">{m.resource_id || "tenant-wide"}</td>
                <td className="py-1.5 pr-3 text-slate-300">{m.role_keys.join(", ")}</td>
                <td className="py-1.5 text-right">
                  {mayManage ? (
                    <Button size="sm" variant="danger" onClick={() => void revoke(m)} disabled={busy}>
                      Revoke
                    </Button>
                  ) : null}
                </td>
              </tr>
            ))}
          </tbody>
        </table>
        </div>
      )}

      {mayManage ? (
        <div className="rounded border border-slate-800 bg-slate-950/60 p-3">
          <h3 className="mb-2 text-xs font-semibold uppercase tracking-wide text-slate-400">Grant membership</h3>
          <div className="flex flex-wrap items-end gap-2">
            <Field label="Resource type">
              <Select className="w-40" value={resourceType} onChange={(e) => setResourceType(e.target.value)}>
                {RESOURCE_TYPES.map((t) => (
                  <option key={t} value={t}>{t}</option>
                ))}
              </Select>
            </Field>
            {resourceType !== "tenant" ? (
              <Field label="Resource ID">
                <Input className="w-64 font-mono" value={resourceId} onChange={(e) => setResourceId(e.target.value)} />
              </Field>
            ) : null}
            <Button size="sm" onClick={grant} disabled={busy}>Grant</Button>
          </div>
          <div className="mt-2 flex flex-wrap gap-3">
            {roles.map((r) => (
              <label key={r} className="flex items-center gap-1.5 text-sm text-slate-300">
                <input type="checkbox" checked={selectedRoles.has(r)} onChange={() => toggleRole(r)} />
                {r}
              </label>
            ))}
          </div>
        </div>
      ) : (
        <NeedsPermission action="Changing memberships" permission="manage_permissions" />
      )}
    </Card>
  );
}

// ---------------------------------------------------------------- credentials

function CredentialsCard(props: {
  member: Identity;
  onError: (msg: string) => void;
  onNotice: (msg: string) => void;
}) {
  const { member } = props;
  const [credentials, setCredentials] = useState<CredentialLocal[]>([]);
  // Revoking your own needs no permission, and only your own are listed without it.
  const mayCreate = useMayAdminister("manage_permissions", "credential");
  const [loading, setLoading] = useState(false);
  const [busy, setBusy] = useState(false);
  const [credName, setCredName] = useState("");
  const [secret, setSecret] = useState<string | null>(null);
  const [copied, setCopied] = useState(false);

  const load = useCallback(async () => {
    setLoading(true);
    try {
      const list = unwrap<CredentialLocal[]>(
        (await api.get(`/identities/${member.id}/credentials`)) as unknown,
      ) ?? [];
      setCredentials(list);
    } catch (e) {
      props.onError(errText(e));
    } finally {
      setLoading(false);
    }
  }, [member.id, props.onError]);

  useEffect(() => {
    void load();
  }, [load]);

  const createApiKey = async () => {
    setBusy(true);
    try {
      const res = unwrap<CreateCredentialResult>(
        await api.post(`/identities/${member.id}/credentials`, {
          type: "api_key",
          name: credName.trim() || "api key",
        }),
      );
      setSecret(res?.secret ?? null);
      setCredName("");
      props.onNotice("API key created. Store the secret now, it is shown once.");
      await load();
    } catch (e) {
      props.onError(errText(e));
    } finally {
      setBusy(false);
    }
  };

  const revoke = async (c: CredentialLocal) => {
    setBusy(true);
    try {
      await api.del(`/credentials/${c.id}`);
      props.onNotice("Credential revoked.");
      await load();
    } catch (e) {
      props.onError(errText(e));
    } finally {
      setBusy(false);
    }
  };

  const copySecret = async () => {
    if (!secret) return;
    try {
      await navigator.clipboard.writeText(secret);
      setCopied(true);
      setTimeout(() => setCopied(false), 2000);
    } catch {
      setCopied(false);
    }
  };

  return (
    <Card className="p-4">
      <h2 className="mb-2 text-sm font-semibold text-slate-100">
        Credentials: {member.display_name || member.username}
      </h2>
      {secret ? (
        <div className="mb-3">
          <p className="mb-1 text-sm font-medium text-amber-300">
            Secret shown once - copy it now.
          </p>
          <div className="flex items-center gap-2">
            <code className="min-w-0 flex-1 break-all rounded border border-amber-800 bg-amber-950/40 p-2 font-mono text-xs text-amber-100">
              {secret}
            </code>
            <Button size="sm" variant="secondary" onClick={copySecret}>{copied ? "Copied" : "Copy"}</Button>
            <Button size="sm" variant="ghost" onClick={() => setSecret(null)}>Dismiss</Button>
          </div>
        </div>
      ) : null}

      {loading ? (
        <div className="flex items-center gap-2 p-2 text-sm text-slate-400">
          <Spinner label="" /> Loading...
        </div>
      ) : credentials.length === 0 ? (
        <p className="mb-3 text-sm text-slate-500">No credentials.</p>
      ) : (
        <div className="overflow-x-auto">
        <table className="mb-3 w-full text-sm">
          <thead>
            <tr className="border-b border-slate-800 text-left text-xs uppercase tracking-wide text-slate-500">
              <th className="py-1 pr-3 font-medium">Type</th>
              <th className="py-1 pr-3 font-medium">Name</th>
              <th className="py-1 pr-3 font-medium">Prefix</th>
              <th className="py-1 pr-3 font-medium">Status</th>
              <th className="py-1 font-medium" />
            </tr>
          </thead>
          <tbody>
            {credentials.map((c) => (
              <tr key={c.id} className="border-b border-slate-900">
                <td className="py-1.5 pr-3"><Badge>{c.type}</Badge></td>
                <td className="py-1.5 pr-3 text-slate-300">{c.name}</td>
                <td className="py-1.5 pr-3 font-mono text-xs text-slate-400">{c.prefix || "-"}</td>
                <td className="py-1.5 pr-3">
                  <Badge className={c.status === "active" ? "border-emerald-700 text-emerald-300" : ""}>
                    {c.status}
                  </Badge>
                </td>
                <td className="py-1.5 text-right">
                  {c.status === "active" ? (
                    <Button size="sm" variant="danger" onClick={() => void revoke(c)} disabled={busy}>
                      Revoke
                    </Button>
                  ) : null}
                </td>
              </tr>
            ))}
          </tbody>
        </table>
        </div>
      )}

      {mayCreate ? (
        <div className="flex flex-wrap items-end gap-2 rounded border border-slate-800 bg-slate-950/60 p-3">
          <Field label="New API key name">
            <Input
              className="w-full sm:w-64"
              value={credName}
              onChange={(e) => setCredName(e.target.value)}
              placeholder="ci-integration"
            />
          </Field>
          <Button onClick={createApiKey} disabled={busy}>Create API key</Button>
        </div>
      ) : (
        <NeedsPermission action="Creating an API key" permission="manage_permissions" />
      )}
      <p className="mt-2 text-xs text-slate-500">
        API keys authenticate REST/MCP calls as this identity; the secret is hashed with PBKDF2 and
        revocation is immediate.
      </p>
    </Card>
  );
}

// ---------------------------------------------------------------- create user

function CreateUserDialog(props: {
  onClose: () => void;
  onCreated: (msg: string) => void | Promise<void>;
}) {
  const [username, setUsername] = useState("");
  const errorId = useId();
  const [displayName, setDisplayName] = useState("");
  const [email, setEmail] = useState("");
  const [password, setPassword] = useState("");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);

  const submit = async () => {
    if (!username.trim() || !displayName.trim() || password.length < 8) {
      setError("Username, display name and a password of at least 8 characters are required.");
      return;
    }
    setBusy(true);
    setError(null);
    try {
      await api.post("/identities", {
        type: "human",
        username: username.trim(),
        display_name: displayName.trim(),
        email: email.trim(),
        password,
      });
      await props.onCreated(`User "${username.trim()}" created.`);
    } catch (e) {
      setError(errText(e));
    } finally {
      setBusy(false);
    }
  };

  return (
    <Dialog
      open
      onClose={props.onClose}
      title="Create user"
    >
      <div className="space-y-3">
        {error ? <Banner id={errorId} kind="error" text={error} /> : null}
        <div className="grid grid-cols-2 gap-3">
          <Field label="Username">
            <Input value={username} onChange={(e) => setUsername(e.target.value)} />
          </Field>
          <Field label="Display name">
            <Input value={displayName} onChange={(e) => setDisplayName(e.target.value)} />
          </Field>
        </div>
        <Field label="Email (optional)">
          <Input type="email" value={email} onChange={(e) => setEmail(e.target.value)} />
        </Field>
        <Field label="Password" hint="At least 8 characters; stored as PBKDF2 hash.">
          <Input type="password" value={password} onChange={(e) => setPassword(e.target.value)} />
        </Field>
        <div className="flex justify-end gap-2 pt-2">
          <Button variant="secondary" onClick={props.onClose}>Cancel</Button>
          <Button onClick={submit} disabled={busy}>Create</Button>
        </div>
      </div>
    </Dialog>
  );
}
