import { useEffect, useRef, useState } from "react";
import { Link } from "react-router-dom";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Badge, Button, Card, Dialog, Select, Spinner } from "@/components/ui";
import {
  getHierarchyDescendants,
  getMe,
  grantMembership,
  listMemberships,
  listRoles,
  revokeMembership,
  type Identity,
  type Membership,
  type Role,
} from "@/lib/api";
import { grants } from "@/features/board/membershipScope";
import { NeedsPermission, useMayRead } from "../tenantPermission";
import { abilities, permissionsOf, placeInWords, SCOPE_WORDS, type ScopeKind } from "./accessWords";
import { pathText, type Named } from "./lookup";
import { NamePicker } from "./NamePicker";

type GrantableRole = Pick<Role, "key" | "name" | "description" | "permissions">;

/** The seeded roles, for when the server's list cannot be loaded. */
const SEEDED_ROLES: GrantableRole[] = ["tenant_admin", "workspace_admin", "member", "viewer", "agent_worker", "agent_coordinator"].map(
  (key) => ({ key, name: key }),
);

const SCOPES: ScopeKind[] = ["tenant", "workspace", "hierarchy_node", "board"];

const reason = (e: unknown) => (e instanceof Error ? e.message : String(e));
const nameOf = (identity: Identity) => identity.display_name || identity.username || identity.id;
const tenantWide = (m: Membership) => m.resource_type === "tenant";

function linkTo(m: Membership): string | null {
  if (!m.resource || !m.workspace_id) return null;
  if (m.resource_type === "workspace") return `/workspaces/${m.workspace_id}`;
  if (m.resource.archived) return null;
  if (m.resource_type === "board") return `/workspaces/${m.workspace_id}/boards/${m.resource_id}`;
  return `/workspaces/${m.workspace_id}/hierarchy?node=${m.resource_id}`;
}

/** What a membership is on, in one line. */
function resourceName(m: Membership): string {
  if (tenantWide(m)) return "the whole tenant";
  return m.resource?.name ?? `a ${SCOPE_WORDS[m.resource_type]?.toLowerCase() ?? m.resource_type} that no longer exists`;
}

/** One person's or agent's memberships, with granting and revoking them. */
export function AccessCard({ identity }: { identity: Identity }) {
  const client = useQueryClient();
  const person = nameOf(identity);
  const { mayRead, mayManage, own, loading: checking } = useMayRead("membership", identity.id);
  const me = useQuery({ queryKey: ["me"], queryFn: ({ signal }) => getMe(signal), staleTime: 60_000 });
  const roles = useQuery({ queryKey: ["roles"], queryFn: ({ signal }) => listRoles(signal), staleTime: 60_000 });
  const listKey = ["memberships", identity.id];
  const memberships = useQuery({
    queryKey: listKey,
    queryFn: ({ signal }) => listMemberships({ identity_id: identity.id, limit: 200 }, signal),
    enabled: mayRead,
  });
  const items = memberships.data ?? [];
  const [message, setMessage] = useState<{ kind: "error" | "notice"; text: string } | null>(null);
  const [asking, setAsking] = useState<{ membership: Membership; warnings: string[] } | null>(null);
  const messageBox = useRef<HTMLDivElement>(null);

  // The button that was used is disabled or gone by now.
  useEffect(() => {
    if (message) messageBox.current?.focus();
  }, [message]);

  const roleName = (key: string) => roles.data?.find((r) => r.key === key)?.name || key;

  const changed = async (text: string) => {
    await client.invalidateQueries({ queryKey: listKey });
    if (own) void client.invalidateQueries({ queryKey: ["me"] });
    setMessage({ kind: "notice", text });
  };

  const revoke = useMutation({
    mutationFn: (m: Membership) => revokeMembership(m.id),
    onSuccess: (_, m) => {
      setAsking(null);
      return changed(`${person} no longer has ${m.role_keys.map(roleName).join(", ")} on ${resourceName(m)}.`);
    },
    onError: (e) => {
      setAsking(null);
      setMessage({ kind: "error", text: `Nothing was revoked. ${reason(e)}` });
    },
  });

  const askOrRevoke = (m: Membership) => {
    const rest = items.filter((other) => other.id !== m.id);
    const warnings: string[] = [];
    if ((memberships.data?.total ?? 0) === 1) {
      warnings.push(`This is the only access ${person} has. Without it, ${own ? "you" : "they"} can no longer open any board, node or card.`);
    }
    if (own && tenantWide(m)) {
      const ends = (permission: string) =>
        !roles.data ||
        (grants([m], roles.data, permission) && !grants(rest.filter(tenantWide), roles.data, permission));
      const lost = [ends("manage_permissions") && "manage users and access", ends("configure") && "change settings"].filter(Boolean);
      if (lost.length > 0) {
        warnings.push(
          `This is your own access. Without it you ${roles.data ? "can no longer" : "may no longer be able to"} ${lost.join(" or ")}, and you cannot give it back to yourself.`,
        );
      }
    }
    if (warnings.length > 0) setAsking({ membership: m, warnings });
    else revoke.mutate(m);
  };

  return (
    <Card className="min-w-0 p-4">
      <h2 className="mb-2 break-words text-sm font-semibold text-slate-100">Access of {person}</h2>
      {message ? (
        <div
          ref={messageBox}
          tabIndex={-1}
          role={message.kind === "error" ? "alert" : "status"}
          className={
            "mb-3 break-words rounded border px-3 py-2 text-sm " +
            (message.kind === "error"
              ? "border-red-800 bg-red-950/60 text-red-200"
              : "border-emerald-800 bg-emerald-950/60 text-emerald-200")
          }
        >
          {message.text}
        </div>
      ) : null}

      {checking || (mayRead && memberships.isPending) ? (
        <div className="flex items-center gap-2 p-2 text-sm text-slate-400">
          <Spinner label="" /> Loading access…
        </div>
      ) : !mayRead ? (
        <NeedsPermission action="Seeing or changing the access of somebody else" permission="manage_permissions" />
      ) : (
        <>
          {memberships.isError ? (
            <p role="alert" className="mb-3 text-sm text-red-300">
              The access of {person} could not be loaded. {reason(memberships.error)}{" "}
              <button type="button" className="underline" onClick={() => void memberships.refetch()}>Retry</button>
            </p>
          ) : items.length === 0 ? (
            <p className="mb-3 text-sm text-slate-400">{person} has no access yet.</p>
          ) : (
            <div className="overflow-x-auto">
              <table className="mb-3 w-full text-sm">
                <caption className="sr-only">Access of {person}</caption>
                <thead>
                  <tr className="border-b border-slate-800 text-left text-xs uppercase tracking-wide text-slate-500">
                    <th className="py-1 pr-3 font-medium">Where</th>
                    <th className="py-1 pr-3 font-medium">Roles</th>
                    {mayManage ? <th className="py-1 font-medium"><span className="sr-only">Actions</span></th> : null}
                  </tr>
                </thead>
                <tbody>
                  {items.map((m) => {
                    const to = linkTo(m);
                    return (
                      <tr key={m.id} className="border-b border-slate-900 align-top">
                        <td className="py-1.5 pr-3">
                          <div className="flex flex-wrap items-center gap-2">
                            <Badge className="normal-case">{SCOPE_WORDS[m.resource_type] ?? m.resource_type}</Badge>
                            {to ? (
                              <Link to={to} className="break-words text-slate-200 underline underline-offset-2">{m.resource?.name}</Link>
                            ) : m.resource ? (
                              <span className="break-words text-slate-200">{m.resource.name}</span>
                            ) : null}
                            {m.resource?.archived ? <Badge variant="amber">archived</Badge> : null}
                            {!m.resource && !tenantWide(m) ? <Badge variant="amber">no longer exists</Badge> : null}
                          </div>
                          {m.resource && m.resource.path.length > 0 ? (
                            <p className="mt-0.5 break-words text-xs text-slate-400">{pathText(m.resource.path)}</p>
                          ) : null}
                          {!m.resource && !tenantWide(m) ? (
                            <p className="mt-0.5 break-all font-mono text-xs text-slate-400">{m.resource_id}</p>
                          ) : null}
                        </td>
                        <td className="py-1.5 pr-3 text-slate-300">{m.role_keys.map(roleName).join(", ")}</td>
                        {mayManage ? (
                          <td className="py-1.5 text-right">
                            <Button
                              size="sm"
                              variant="danger"
                              aria-label={`Revoke ${m.role_keys.map(roleName).join(", ")} on ${resourceName(m)}`}
                              onClick={() => askOrRevoke(m)}
                              disabled={revoke.isPending}
                            >
                              Revoke
                            </Button>
                          </td>
                        ) : null}
                      </tr>
                    );
                  })}
                </tbody>
              </table>
            </div>
          )}
          {mayManage ? (
            <GrantForm
              key={identity.id}
              identity={identity}
              roles={roles.data ?? SEEDED_ROLES}
              rolesFailed={roles.isError}
              onRetryRoles={() => void roles.refetch()}
              mine={me.data?.memberships}
              onGranted={changed}
              onFailed={(text) => setMessage({ kind: "error", text })}
            />
          ) : (
            <NeedsPermission action="Changing memberships" permission="manage_permissions" />
          )}
        </>
      )}

      {asking ? (
        <Dialog open onClose={() => setAsking(null)} title="Revoke access">
          <p className="break-words text-sm text-slate-300">
            Revoke <strong className="text-slate-100">{asking.membership.role_keys.map(roleName).join(", ")}</strong> on{" "}
            {resourceName(asking.membership)} from {person}?
          </p>
          {asking.warnings.map((text) => (
            <p key={text} className="mt-2 break-words text-sm text-amber-300">{text}</p>
          ))}
          <div className="mt-4 flex justify-end gap-2">
            <Button variant="secondary" onClick={() => setAsking(null)}>Cancel</Button>
            <Button variant="destructive" disabled={revoke.isPending} onClick={() => revoke.mutate(asking.membership)}>
              {revoke.isPending ? "Revoking…" : "Revoke access"}
            </Button>
          </div>
        </Dialog>
      ) : null}
    </Card>
  );
}

function GrantForm(props: {
  identity: Identity;
  roles: GrantableRole[];
  rolesFailed: boolean;
  onRetryRoles: () => void;
  /** The signed-in person's memberships, or undefined while unknown. */
  mine?: Membership[];
  onGranted: (text: string) => Promise<void>;
  onFailed: (text: string) => void;
}) {
  const { identity, roles } = props;
  const person = nameOf(identity);
  const [scope, setScope] = useState<ScopeKind>("tenant");
  const [place, setPlace] = useState<Named | null>(null);
  const [chosen, setChosen] = useState<string[]>([]);
  const [missing, setMissing] = useState<"place" | "roles" | null>(null);
  const placeInput = useRef<HTMLInputElement>(null);
  const roleBoxes = useRef<HTMLFieldSetElement>(null);
  const below = useQuery({
    queryKey: ["nodes-below", place?.id],
    queryFn: async () => (await getHierarchyDescendants(place!.id)).filter((node) => node.id !== place!.id),
    enabled: scope === "hierarchy_node" && !!place,
    staleTime: 30_000,
  });

  // The server refuses a role with a permission the granter does not hold tenant-wide.
  const held = props.mine && !props.rolesFailed
    ? permissionsOf(roles, props.mine.filter(tenantWide).flatMap((m) => m.role_keys))
    : null;
  const beyondMe = (role: GrantableRole) => !!held && !held.has("*") && (role.permissions ?? []).some((p) => !held.has(p));

  const grant = useMutation({
    // What was asked for travels along: the form may change while this runs.
    mutationFn: (asked: { scope: ScopeKind; place: Named | null; keys: string[] }) =>
      grantMembership({
        identity_id: identity.id,
        resource_type: asked.scope,
        ...(asked.place ? { resource_id: asked.place.id, workspace_id: asked.place.workspaceId } : {}),
        role_keys: asked.keys,
      }),
    onSuccess: async (_, asked) => {
      const names = asked.keys.map((key) => roles.find((r) => r.key === key)?.name || key).join(", ");
      setPlace(null);
      setChosen([]);
      await props.onGranted(`${person} now has ${names} on ${asked.place?.name ?? "the whole tenant"}.`);
    },
    onError: (e) => props.onFailed(`Nothing was granted. ${reason(e)}`),
  });

  const submit = () => {
    if (scope !== "tenant" && !place) {
      setMissing("place");
      placeInput.current?.focus();
    } else if (chosen.length === 0) {
      setMissing("roles");
      roleBoxes.current?.querySelector<HTMLInputElement>("input:not(:disabled)")?.focus();
    } else {
      setMissing(null);
      grant.mutate({ scope, place, keys: chosen });
    }
  };

  const allowed = permissionsOf(roles, chosen);
  const can = abilities(allowed, scope);
  const where = placeInWords(scope, place, below.data);

  return (
    <form
      className="rounded border border-slate-800 bg-slate-950/60 p-3"
      onSubmit={(event) => {
        event.preventDefault();
        submit();
      }}
    >
      <h3 className="mb-2 text-xs font-semibold uppercase tracking-wide text-slate-400">Give access</h3>
      <div className="grid gap-3 sm:grid-cols-[11rem_minmax(0,1fr)]">
        <label className="block text-sm">
          <span className="mb-1 block text-slate-300">Where</span>
          <Select
            value={scope}
            onChange={(event) => {
              setScope(event.target.value as ScopeKind);
              setPlace(null);
              setMissing(null);
            }}
          >
            {SCOPES.map((s) => <option key={s} value={s}>{SCOPE_WORDS[s]}</option>)}
          </Select>
        </label>
        {scope !== "tenant" ? (
          <NamePicker
            key={scope}
            ref={placeInput}
            kind={scope}
            label={SCOPE_WORDS[scope]}
            value={place}
            onChange={(item) => {
              setPlace(item);
              if (item) setMissing(null);
            }}
            error={missing === "place" ? `Choose a ${SCOPE_WORDS[scope].toLowerCase()} from the list.` : null}
          />
        ) : null}
      </div>

      <fieldset ref={roleBoxes} className="mt-3">
        <legend className="text-sm text-slate-300">Roles</legend>
        <div className="mt-1 flex flex-wrap gap-x-4 gap-y-1">
          {roles.map((r) => (
            <label key={r.key} className="flex min-h-6 items-center gap-1.5 text-sm text-slate-300" title={r.description}>
              <input
                type="checkbox"
                checked={chosen.includes(r.key)}
                disabled={beyondMe(r)}
                onChange={() => {
                  setMissing(null);
                  setChosen(chosen.includes(r.key) ? chosen.filter((key) => key !== r.key) : [...chosen, r.key]);
                }}
              />
              {r.name || r.key}
              {beyondMe(r) ? <>{" "}<span className="text-xs text-slate-400">(allows more than you may)</span></> : null}
            </label>
          ))}
        </div>
        {missing === "roles" ? <p role="alert" className="mt-1 text-xs text-red-300">Choose at least one role.</p> : null}
        {props.rolesFailed ? (
          <p className="mt-1 text-xs text-amber-300">
            The roles could not be loaded, so what they allow is not shown.{" "}
            <button type="button" className="underline" onClick={props.onRetryRoles}>Retry</button>
          </p>
        ) : null}
      </fieldset>

      {chosen.length > 0 && where && can ? (
        <p aria-live="polite" className="mt-3 break-words text-sm text-slate-200">
          {person} will be able to {can} {where}.
          {scope !== "tenant" && allowed.has("manage_permissions")
            ? " Managing users and access is not included: that needs the role on the whole tenant."
            : ""}
        </p>
      ) : null}
      <Button type="submit" size="sm" className="mt-3" disabled={grant.isPending}>
        {grant.isPending ? "Granting…" : "Grant"}
      </Button>
    </form>
  );
}
