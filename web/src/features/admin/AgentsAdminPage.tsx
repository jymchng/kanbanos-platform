/**
 * AgentsAdminPage — agent administration.
 *
 * Lists agent identities (typed listIdentities({type:"agent"})) joined with
 * agent profiles (typed listAgents), registers new agents (POST /agents ->
 * one-time token shown once with copy button), edits memberships per
 * identity (typed listMemberships + POST /memberships + DELETE
 * /memberships/{id} with role keys from GET /roles) and shows the
 * capability catalogue (GET /agent/capabilities).
 *
 * lib/api usage: listIdentities, listAgents and listMemberships are typed
 * helpers returning Page<T>. Agent registration, capability catalogue, role
 * catalogue, membership grant and revoke have no typed helper in the
 * scaffold client (which also has no generic `api` export), so they go
 * through a local rawCall() mirroring the client conventions.
 */
import { useCallback, useEffect, useId, useMemo, useRef, useState } from "react";
import { getToken, listAgents, listIdentities, listMemberships } from "@/lib/api";
import type { AgentProfile, Identity, Membership } from "@/lib/api";
import { Badge } from "@/components/ui/Badge";
import { Button } from "@/components/ui/Button";
import { Card } from "@/components/ui/Card";
import { Dialog } from "@/components/ui/Dialog";
import { EmptyState } from "@/components/ui/EmptyState";
import { Input } from "@/components/ui/Input";
import { Select } from "@/components/ui/Select";
import { Spinner } from "@/components/ui/Spinner";
import { VirtualList } from "@/components/ui/VirtualList";
import { formatNumber } from "@/lib/format";
import { NeedsPermission, useMayAdminister } from "./tenantPermission";

// ---------------------------------------------------------------- helpers

interface Role {
  key: string;
  name: string;
  description?: string;
}

interface Capability {
  key: string;
  name: string;
  description?: string;
}

interface RegisterResult {
  profile: AgentProfile;
  token: string;
}

const RESOURCE_TYPES = ["tenant", "workspace", "hierarchy_node", "board"];

/** Estimated height of one agent row before VirtualList measures it. */
const AGENT_ROW_HEIGHT = 56;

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
      <span className="mb-1 block text-slate-300">{props.label}</span>
      {props.children}
      {props.hint ? <span className="mt-1 block text-xs text-slate-500">{props.hint}</span> : null}
    </label>
  );
}

// ---------------------------------------------------------------- page

export default function AgentsAdminPage() {
  const [identities, setIdentities] = useState<Identity[]>([]);
  const [profiles, setProfiles] = useState<AgentProfile[]>([]);
  const [roles, setRoles] = useState<Role[]>([]);
  const [capabilities, setCapabilities] = useState<Capability[]>([]);
  const [selectedId, setSelectedId] = useState<string | null>(null);
  const [loading, setLoading] = useState(true);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [notice, setNotice] = useState<string | null>(null);
  const mayAddIdentity = useMayAdminister("manage_permissions", "identity");
  const mayAddCredential = useMayAdminister("manage_permissions", "credential");
  const mayManage = mayAddIdentity && mayAddCredential;
  const mayConfigure = useMayAdminister("configure", "agent");
  const mayRegister = mayManage && mayConfigure;
  const [showRegister, setShowRegister] = useState(false);

  const selected = identities.find((i) => i.id === selectedId) ?? null;
  const selectedProfile = useMemo(
    () => profiles.find((p) => p.id === selectedId) ?? null,
    [profiles, selectedId],
  );

  // The identity list is a single-select listbox: the selected row is also the
  // roving tab stop, so virtualization can keep the focused row mounted.
  const selectedIndex = Math.max(0, identities.findIndex((i) => i.id === selectedId));
  const rowRefs = useRef<Array<HTMLDivElement | null>>([]);
  const pendingRowFocus = useRef<number | null>(null);
  // Bumped on every keyboard move so a move that lands on the already-focused
  // index still runs the focus effect.
  const [focusRequest, setFocusRequest] = useState(0);

  useEffect(() => {
    const target = pendingRowFocus.current;
    if (target === null) return;
    const node = rowRefs.current[target];
    if (!node) return; // VirtualList mounts the active row on the next pass
    pendingRowFocus.current = null;
    node.focus();
  }, [focusRequest, identities.length]);

  const selectAgent = (index: number, moveFocus = false) => {
    if (index < 0 || index >= identities.length) return;
    setSelectedId(identities[index].id);
    if (moveFocus) {
      pendingRowFocus.current = index;
      setFocusRequest((version) => version + 1);
    }
  };

  const onAgentListKeyDown = (event: React.KeyboardEvent<HTMLDivElement>) => {
    if (identities.length === 0) return;
    switch (event.key) {
      case "ArrowDown":
        event.preventDefault();
        selectAgent(Math.min(selectedIndex + 1, identities.length - 1), true);
        break;
      case "ArrowUp":
        event.preventDefault();
        selectAgent(Math.max(selectedIndex - 1, 0), true);
        break;
      case "Home":
        event.preventDefault();
        selectAgent(0, true);
        break;
      case "End":
        event.preventDefault();
        selectAgent(identities.length - 1, true);
        break;
      case "Enter":
      case " ":
        event.preventDefault();
        selectAgent(selectedIndex);
        break;
      default:
        break;
    }
  };

  const loadAll = useCallback(async () => {
    setLoading(true);
    setError(null);
    try {
      const [ids, profs] = await Promise.all([listIdentities({ type: "agent" }), listAgents()]);
      const [rls, caps] = await Promise.all([
        rawCall<Role[]>("GET", "/roles").catch(() => [] as Role[]),
        rawCall<Capability[]>("GET", "/agent/capabilities").catch(() => [] as Capability[]),
      ]);
      setIdentities(ids.items);
      setProfiles(profs.items);
      setRoles(Array.isArray(rls) ? rls : []);
      setCapabilities(Array.isArray(caps) ? caps : []);
      setSelectedId((cur) =>
        cur && ids.items.some((i) => i.id === cur) ? cur : ids.items[0]?.id ?? null,
      );
    } catch (e) {
      setError(errText(e));
    } finally {
      setLoading(false);
    }
  }, []);

  useEffect(() => {
    void loadAll();
  }, [loadAll]);

  return (
    <div className="space-y-4 px-4 py-6 md:px-6">
      <div className="flex flex-wrap items-center gap-3 border-b border-slate-800 pb-2">
        <h1 className="text-sm font-bold uppercase tracking-[0.12em] text-slate-200">Agents</h1>
        <div className="ml-auto flex gap-2">
          {mayRegister ? (
            <Button variant="outline" onClick={() => setShowRegister(true)}>Register agent</Button>
          ) : null}
          <Button variant="ghost" onClick={() => void loadAll()}>Reload</Button>
        </div>
      </div>

      {mayRegister ? null : (
        <NeedsPermission
          action="Registering an agent"
          permission={[mayConfigure ? "" : "configure", mayManage ? "" : "manage_permissions"].filter(Boolean).join(" and ")}
        />
      )}
      {error ? <Banner kind="error" text={error} /> : null}
      {notice ? <Banner kind="notice" text={notice} /> : null}

      <div className="grid grid-cols-1 gap-4 lg:grid-cols-[minmax(260px,1fr)_3fr]">
        <Card className="min-w-0 p-3">
          <h2 className="mb-2 text-xs font-semibold uppercase tracking-wide text-slate-400">
            Agent identities ({formatNumber(identities.length)})
          </h2>
          {loading ? (
            <div className="flex items-center gap-2 p-2 text-sm text-slate-400">
              <Spinner label="" /> Loading...
            </div>
          ) : identities.length === 0 ? (
            <EmptyState title="No agents" description="Register the first agent identity." />
          ) : (
            <div
              role="listbox"
              aria-label="Agent identities"
              onKeyDown={onAgentListKeyDown}
            >
              <VirtualList
                items={identities}
                getKey={(identity) => identity.id}
                activeIndex={identities.length > 0 ? selectedIndex : undefined}
                estimateSize={AGENT_ROW_HEIGHT}
                overscan={4}
                className="max-h-[60vh]"
                renderItem={(identity, index) => {
                  const prof = profiles.find((p) => p.id === identity.id);
                  const isSelected = identity.id === selectedId;
                  return (
                    <div
                      ref={(node) => {
                        rowRefs.current[index] = node;
                      }}
                      role="option"
                      aria-selected={isSelected}
                      aria-posinset={index + 1}
                      aria-setsize={identities.length}
                      aria-label={`${identity.display_name || identity.username} (@${identity.username || identity.id.slice(0, 8)}), ${prof?.status ?? identity.status}`}
                      tabIndex={index === selectedIndex ? 0 : -1}
                      onClick={() => selectAgent(index)}
                      onFocus={() => {
                        if (index !== selectedIndex) selectAgent(index);
                      }}
                      className={
                        "mx-0.5 cursor-pointer rounded px-2 py-1.5 text-left outline-none " +
                        (isSelected
                          ? "bg-indigo-950/70 ring-1 ring-indigo-800 focus-visible:ring-2 focus-visible:ring-indigo-600"
                          : "hover:bg-slate-900 focus-visible:ring-1 focus-visible:ring-slate-600")
                      }
                    >
                      <div className="flex items-center gap-2">
                        <span className="truncate text-sm text-slate-200">
                          {identity.display_name || identity.username}
                        </span>
                        <Badge className="ml-auto shrink-0 normal-case">{prof?.status ?? identity.status}</Badge>
                      </div>
                      <div className="mt-0.5 flex items-center gap-2 text-xs text-slate-500">
                        <span className="font-mono">@{identity.username || identity.id.slice(0, 8)}</span>
                        {prof ? (
                          <span className="ml-auto truncate">
                            {prof.provider ?? "-"}/{prof.model ?? "-"}
                          </span>
                        ) : null}
                      </div>
                    </div>
                  );
                }}
              />
            </div>
          )}
        </Card>

        <div className="min-w-0 space-y-4">
          {selected ? (
            <>
              <Card className="p-4">
                <div className="mb-2 flex flex-wrap items-center gap-2">
                  <h2 className="text-base font-semibold text-slate-100">
                    {selected.display_name || selected.username}
                  </h2>
                  <Badge className="font-mono normal-case">@{selected.username || selected.id.slice(0, 8)}</Badge>
                  {selectedProfile ? (
                    <Badge className="normal-case">{selectedProfile.status}</Badge>
                  ) : null}
                  <span className="ml-auto font-mono text-xs text-slate-500">{selected.id}</span>
                </div>
                {selectedProfile ? (
                  <div className="grid grid-cols-2 gap-3 text-sm md:grid-cols-4">
                    <Fact label="Provider" value={selectedProfile.provider || "-"} />
                    <Fact label="Model" value={selectedProfile.model || "-"} />
                    <Fact label="Runtime" value={selectedProfile.runtime || "-"} />
                    <Fact label="Endpoint" value={selectedProfile.endpoint || "-"} />
                    <Fact label="Max concurrent tasks" value={formatNumber(selectedProfile.max_concurrent_tasks ?? 0)} />
                    <Fact label="Max concurrent executions" value={formatNumber(selectedProfile.max_concurrent_executions ?? 0)} />
                    <Fact label="Max active delegations" value={formatNumber(selectedProfile.max_active_delegations ?? 0)} />
                    <Fact label="Active tasks" value={formatNumber(selectedProfile.active_tasks ?? 0)} />
                  </div>
                ) : (
                  <p className="text-sm text-slate-500">
                    No agent profile for this identity (register it under POST /agents).
                  </p>
                )}
                {selectedProfile && (selectedProfile.capabilities ?? []).length > 0 ? (
                  <div className="mt-3">
                    <h3 className="mb-1 text-xs font-semibold uppercase tracking-wide text-slate-400">
                      Capabilities
                    </h3>
                    <div className="flex flex-wrap gap-1">
                      {(selectedProfile.capabilities ?? []).map((c) => (
                        <Badge key={c} className="normal-case">{c}</Badge>
                      ))}
                    </div>
                  </div>
                ) : null}
                {selected.description ? (
                  <p className="mt-3 text-sm text-slate-400">{selected.description}</p>
                ) : null}
              </Card>

              <MembershipEditor
                identity={selected}
                roles={roles}
                busy={busy}
                setBusy={setBusy}
                onError={setError}
                onNotice={setNotice}
              />
            </>
          ) : (
            <Card className="p-6">
              <EmptyState title="No agent selected" description="Select an agent on the left." />
            </Card>
          )}

          <Card className="p-4">
            <h2 className="mb-2 text-sm font-semibold text-slate-100">Capability catalogue</h2>
            {capabilities.length === 0 ? (
              <p className="text-sm text-slate-500">No capabilities registered.</p>
            ) : (
              <div className="grid grid-cols-1 gap-2 md:grid-cols-2 xl:grid-cols-3">
                {capabilities.map((c) => (
                  <div key={c.key} className="min-w-0 rounded border border-slate-800 bg-slate-900/50 p-2 text-sm">
                    <div className="flex min-w-0 flex-wrap items-center gap-x-2">
                      <span className="min-w-0 font-medium text-slate-200">{c.name}</span>
                      <span className="ml-auto break-all font-mono text-xs text-slate-500">{c.key}</span>
                    </div>
                    {c.description ? <p className="mt-0.5 text-xs text-slate-400">{c.description}</p> : null}
                  </div>
                ))}
              </div>
            )}
          </Card>
        </div>
      </div>

      {showRegister ? (
        <RegisterAgentDialog
          onClose={() => setShowRegister(false)}
          onRegistered={async (msg) => {
            setShowRegister(false);
            setNotice(msg);
            await loadAll();
          }}
        />
      ) : null}
    </div>
  );
}

function Fact(props: { label: string; value: string }) {
  return (
    <div className="rounded border border-slate-800 bg-slate-900/50 p-2">
      <div className="text-xs text-slate-500">{props.label}</div>
      <div className="truncate text-slate-200">{props.value}</div>
    </div>
  );
}

// ---------------------------------------------------------------- memberships

function MembershipEditor(props: {
  identity: Identity;
  roles: Role[];
  busy: boolean;
  setBusy: (b: boolean) => void;
  onError: (msg: string) => void;
  onNotice: (msg: string) => void;
}) {
  const { identity, roles } = props;
  const [memberships, setMemberships] = useState<Membership[]>([]);
  const mayManage = useMayAdminister("manage_permissions", "membership");
  const [loading, setLoading] = useState(false);
  const [resourceType, setResourceType] = useState("tenant");
  const [resourceId, setResourceId] = useState("");
  const [selectedRoles, setSelectedRoles] = useState<Set<string>>(new Set(["member"]));

  const loadMemberships = useCallback(async () => {
    setLoading(true);
    try {
      const page = await listMemberships({ identity_id: identity.id });
      setMemberships(page.items);
    } catch (e) {
      props.onError(errText(e));
    } finally {
      setLoading(false);
    }
  }, [identity.id, props.onError]);

  useEffect(() => {
    void loadMemberships();
  }, [loadMemberships]);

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
    props.setBusy(true);
    try {
      await rawCall("POST", "/memberships", {
        identity_id: identity.id,
        resource_type: resourceType,
        ...(needsResource ? { resource_id: resourceId.trim() } : {}),
        ...(resourceType === "workspace" ? { workspace_id: resourceId.trim() } : {}),
        role_keys: Array.from(selectedRoles),
      });
      props.onNotice("Membership granted.");
      setResourceId("");
      await loadMemberships();
    } catch (e) {
      props.onError(errText(e));
    } finally {
      props.setBusy(false);
    }
  };

  const revoke = async (m: Membership) => {
    props.setBusy(true);
    try {
      await rawCall("DELETE", `/memberships/${m.id}`);
      props.onNotice("Membership revoked.");
      await loadMemberships();
    } catch (e) {
      props.onError(errText(e));
    } finally {
      props.setBusy(false);
    }
  };

  return (
    <Card className="p-4">
      <h2 className="mb-2 text-sm font-semibold text-slate-100">
        Memberships for {identity.display_name || identity.username}
      </h2>
      {loading ? (
        <div className="flex items-center gap-2 p-2 text-sm text-slate-400">
          <Spinner label="" /> Loading memberships...
        </div>
      ) : memberships.length === 0 ? (
        <p className="mb-3 text-sm text-slate-500">{mayManage ? "No memberships. Grant one below." : "No memberships."}</p>
      ) : (
        <div className="overflow-x-auto">
          <table className="mb-3 w-full text-sm">
            <thead>
              <tr className="border-b border-slate-800 text-left text-xs uppercase tracking-wide text-slate-500">
                <th className="py-1 pr-3 font-medium">Resource</th>
                <th className="py-1 pr-3 font-medium">Resource ID</th>
                <th className="py-1 pr-3 font-medium">Roles</th>
                <th className="py-1 font-medium"><span className="sr-only">Actions</span></th>
              </tr>
            </thead>
            <tbody>
              {memberships.map((m) => (
                <tr key={m.id} className="border-b border-slate-900">
                  <td className="py-1.5 pr-3">
                    <Badge className="normal-case">{m.resource_type}</Badge>
                  </td>
                  <td className="py-1.5 pr-3 font-mono text-xs text-slate-400">
                    {m.resource_id || "tenant-wide"}
                  </td>
                  <td className="py-1.5 pr-3 text-slate-300">{m.role_keys.join(", ")}</td>
                  <td className="py-1.5 text-right">
                    {mayManage ? (
                      <Button size="sm" variant="destructive" onClick={() => void revoke(m)} disabled={props.busy}>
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
              <Select className="w-44" value={resourceType} onChange={(e) => setResourceType(e.target.value)}>
                {RESOURCE_TYPES.map((t) => (
                  <option key={t} value={t}>{t}</option>
                ))}
              </Select>
            </Field>
            {resourceType !== "tenant" ? (
              <Field label={resourceType === "workspace" ? "Workspace ID" : "Resource ID"}>
                <Input
                  className="w-72 font-mono"
                  value={resourceId}
                  onChange={(e) => setResourceId(e.target.value)}
                  placeholder={resourceType === "workspace" ? "workspace uuid" : "node/board uuid"}
                />
              </Field>
            ) : null}
            <Button size="sm" onClick={() => void grant()} disabled={props.busy}>Grant</Button>
          </div>
          <div className="mt-2 flex flex-wrap gap-3">
            {roles.map((r) => (
              <label key={r.key} className="flex items-center gap-1.5 text-sm text-slate-300" title={r.description}>
                <input type="checkbox" checked={selectedRoles.has(r.key)} onChange={() => toggleRole(r.key)} />
                {r.key}
              </label>
            ))}
            {roles.length === 0 ? <span className="text-sm text-slate-500">No roles found.</span> : null}
          </div>
        </div>
      ) : (
        <NeedsPermission action="Changing memberships" permission="manage_permissions" />
      )}
    </Card>
  );
}

// ---------------------------------------------------------------- register

function RegisterAgentDialog(props: {
  onClose: () => void;
  onRegistered: (msg: string) => void | Promise<void>;
}) {
  const [username, setUsername] = useState("");
  const errorId = useId();
  const [displayName, setDisplayName] = useState("");
  const [provider, setProvider] = useState("anthropic");
  const [model, setModel] = useState("");
  const [runtime, setRuntime] = useState("headless-cli");
  const [capabilities, setCapabilities] = useState("");
  const [maxTasks, setMaxTasks] = useState(2);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [result, setResult] = useState<RegisterResult | null>(null);
  const [copied, setCopied] = useState(false);

  const submit = async () => {
    if (!username.trim() || !displayName.trim()) {
      setError("Username and display name are required.");
      return;
    }
    setBusy(true);
    setError(null);
    try {
      const res = await rawCall<RegisterResult>("POST", "/agents", {
        username: username.trim(),
        display_name: displayName.trim(),
        provider: provider.trim(),
        model: model.trim(),
        runtime: runtime.trim(),
        capabilities: capabilities
          .split(",")
          .map((s) => s.trim())
          .filter(Boolean),
        max_concurrent_tasks: maxTasks,
      });
      setResult(res);
    } catch (e) {
      setError(errText(e));
    } finally {
      setBusy(false);
    }
  };

  const copyToken = async () => {
    if (!result?.token) return;
    try {
      await navigator.clipboard.writeText(result.token);
      setCopied(true);
      setTimeout(() => setCopied(false), 2000);
    } catch {
      setCopied(false);
    }
  };

  if (result) {
    return (
      <Dialog open onClose={props.onClose} title="Agent registered" widthClassName="max-w-xl">
        <div className="space-y-3">
          <Banner kind="notice" text={`Agent "${result.profile.id}" registered successfully.`} />
          <div>
            <p className="mb-1 text-sm font-medium text-amber-300">
              One-time agent token - copy it now, it is shown only once.
            </p>
            <div className="flex items-center gap-2">
              <code className="min-w-0 flex-1 break-all rounded border border-amber-900 bg-amber-950/40 p-2 font-mono text-xs text-amber-100">
                {result.token}
              </code>
              <Button size="sm" variant="outline" onClick={() => void copyToken()}>
                {copied ? "Copied" : "Copy"}
              </Button>
            </div>
            <p className="mt-2 text-xs text-slate-500">
              Only a PBKDF2 hash is stored server-side. Use the token as a bearer credential for the
              agent API and MCP endpoints.
            </p>
          </div>
          <div className="flex justify-end border-t border-slate-800 pt-3">
            <Button variant="outline" onClick={props.onClose}>Done</Button>
          </div>
        </div>
      </Dialog>
    );
  }

  return (
    <Dialog open onClose={props.onClose} title="Register agent" widthClassName="max-w-xl">
      <div className="space-y-3">
        {error ? <Banner id={errorId} kind="error" text={error} /> : null}
        <div className="grid grid-cols-2 gap-3">
          <Field label="Username">
            <Input value={username} onChange={(e) => setUsername(e.target.value)} placeholder="atlas" />
          </Field>
          <Field label="Display name">
            <Input value={displayName} onChange={(e) => setDisplayName(e.target.value)} placeholder="Atlas" />
          </Field>
          <Field label="Provider">
            <Input value={provider} onChange={(e) => setProvider(e.target.value)} />
          </Field>
          <Field label="Model">
            <Input value={model} onChange={(e) => setModel(e.target.value)} placeholder="claude-sonnet" />
          </Field>
          <Field label="Runtime">
            <Input value={runtime} onChange={(e) => setRuntime(e.target.value)} />
          </Field>
          <Field label="Max concurrent tasks">
            <Input
              type="number"
              min={1}
              value={maxTasks}
              onChange={(e) => setMaxTasks(Number(e.target.value) || 1)}
            />
          </Field>
        </div>
        <Field label="Capabilities (comma separated)" hint="Matched against task type required_capabilities">
          <Input
            value={capabilities}
            onChange={(e) => setCapabilities(e.target.value)}
            placeholder="backend-development, code-review, testing"
          />
        </Field>
        <p className="text-xs text-slate-500">
          Registration creates the agent identity, profile and a long-lived agent token credential.
        </p>
        <div className="flex justify-end gap-2 border-t border-slate-800 pt-3">
          <Button variant="outline" onClick={props.onClose}>Cancel</Button>
          <Button onClick={() => void submit()} disabled={busy}>Register</Button>
        </div>
      </div>
    </Dialog>
  );
}
