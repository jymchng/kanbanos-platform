import type { ComponentType } from "react";
import { cleanup, render, screen, waitFor } from "@testing-library/react";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { MemoryRouter } from "react-router-dom";
import { afterEach, describe, expect, it, vi } from "vitest";
import AgentsAdminPage from "../AgentsAdminPage";
import AutomationsPage from "../AutomationsPage";
import EntityDesignerPage from "../EntityDesignerPage";
import FeatureFlagsPage from "../FeatureFlagsPage";
import HierarchyDesignerPage from "../HierarchyDesignerPage";
import SettingsPage from "../SettingsPage";
import WorkflowDesignerPage from "../WorkflowDesignerPage";

const person = { id: "u1", tenant_id: "t1", type: "human", username: "ann", display_name: "Ann", status: "active" };
const roles = [
  { key: "tenant_admin", permissions: ["configure", "manage_permissions"] },
  { key: "viewer", permissions: ["view"] },
];

/** What each GET answers; anything else is an empty list. */
function serve(role: string, override: Record<string, unknown>) {
  const config = { id: "c1", key: "main", name: "Main", status: "published", latest_version: 1 };
  const answers: Record<string, unknown> = {
    "/me": { identity: person, memberships: [{ resource_type: "tenant", role_keys: [role] }] },
    "/roles": roles,
    "/policies/rules": [],
    "/tenants/t1": { id: "t1", name: "Acme", slug: "acme", config: {} },
    "/identities": [person],
    "/memberships": [{ id: "m1", identity_id: "u1", resource_type: "tenant", role_keys: ["viewer"] }],
    "/identities/u1/credentials": [{ id: "k1", type: "api_key", name: "ci", status: "active" }],
    "/feature-flags": [{ key: "beta", mode: "default", percentage: 0, enabled: false, default: false, configured: true }],
    "/entity-types": [{ key: "risk", name: "Risk", attributes: [] }],
    "/configurations": [config],
    "/configurations/c1/versions": [{ version: 1, status: "published", document: {} }],
    "/automations": [{ id: "a1", tenant_id: "t1", key: "r", name: "Rule", enabled: true, trigger: { type: "x" }, actions: [] }],
    ...override,
  };
  vi.stubGlobal("fetch", vi.fn(async (url: string) => {
    const path = String(url).replace(/^.*\/api\/v1/, "").replace(/\?.*$/, "");
    const data = path in answers ? answers[path] : [];
    const ok = data !== "fail";
    const body = ok ? { data } : { data: { error: { code: "internal_error", message: "offline" } } };
    return new Response(JSON.stringify(body), { status: ok ? 200 : 500, headers: { "Content-Type": "application/json" } });
  }));
}

function open(Page: ComponentType, role: string, override: Record<string, unknown> = {}) {
  serve(role, override);
  render(
    <QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}>
      <MemoryRouter><Page /></MemoryRouter>
    </QueryClientProvider>,
  );
}

const pages: [string, ComponentType, string[], RegExp[]][] = [
  ["automations", AutomationsPage, ["New rule", "Edit", "Delete", "Disable", "Routing simulator"], [/^Changing or testing rules needs the configure/]],
  ["workflow", WorkflowDesignerPage, ["New workflow", "Save draft", "Publish"], [/^Changing a workflow needs the configure/]],
  ["hierarchy", HierarchyDesignerPage, ["New schema", "Save draft", "Publish"], [/^Changing a schema needs the configure/]],
  ["entity types", EntityDesignerPage, ["New entity type", "Save (upsert)", "+ Add attribute"], [/^Changing entity types needs the configure/]],
  ["feature flags", FeatureFlagsPage, ["Save", "Reset"], [/^Changing a flag needs the configure/]],
  ["agents", AgentsAdminPage, ["Register agent", "Grant", "Revoke viewer on the whole tenant"],
    [/^Registering an agent needs the configure and manage_permissions/, /^Changing memberships needs the manage_permissions/]],
  ["settings", SettingsPage, ["Save terminology", "Save locale", "Create user", "Grant", "Revoke viewer on the whole tenant", "Create API key"],
    [/^Changing labels needs the configure/, /^Changing the locale needs the configure/, /^Adding a user needs the manage_permissions/,
      /^Changing memberships needs the manage_permissions/, /^Creating an API key needs the manage_permissions/]],
];

const line = (text: RegExp) => screen.findByText((_, el) => el?.tagName === "P" && text.test(el.textContent ?? ""));
const anyLine = () => screen.queryByText((_, el) => el?.tagName === "P" && /permission for the whole tenant\.$/.test(el.textContent ?? ""));
const offered = (actions: string[]) =>
  waitFor(() => { for (const name of actions) expect(screen.getAllByRole("button", { name }).length).toBeGreaterThan(0); });
const settled = () => waitFor(() => expect(vi.mocked(fetch).mock.calls.some(([url]) => String(url).includes("/policies/rules"))).toBe(true));

afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
});

describe.each(pages)("%s page", (name, Page, actions, lines) => {
  it("offers its actions to a tenant administrator", async () => {
    open(Page, "tenant_admin");
    await offered(actions);
    expect(anyLine()).toBeNull();
  });

  it("shows a viewer what permission is needed instead", async () => {
    open(Page, "viewer");
    for (const text of lines) expect(await line(text)).toBeTruthy();
    for (const action of actions) expect(screen.queryByRole("button", { name: action })).toBeNull();
    // Your own credentials can be revoked without the permission.
    if (name === "settings") expect(await screen.findAllByRole("button", { name: "Revoke" })).toHaveLength(1);
  });

  // The settings page itself cannot load without /me.
  it.each(name === "settings" ? ["/roles", "/policies/rules"] : ["/me", "/roles", "/policies/rules"])(
    "keeps its actions when %s fails to load", async (path) => {
      open(Page, "viewer", { [path]: "fail" });
      if (path === "/policies/rules") await settled();
      await offered(actions);
      expect(anyLine()).toBeNull();
    });

  it("keeps its actions when a policy rule may allow them", async () => {
    open(Page, "viewer", { "/policies/rules": [{ key: "r", effect: "allow", actions: ["*"] }] });
    await settled();
    await offered(actions);
    expect(anyLine()).toBeNull();
  });
});
