import { cleanup, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { MemoryRouter } from "react-router-dom";
import { afterEach, describe, expect, it, vi } from "vitest";
import type { Identity } from "@/lib/api";
import { AccessCard } from "../access/AccessCard";
import AgentsAdminPage from "../AgentsAdminPage";
import SettingsPage from "../SettingsPage";

const uuid = (n: number) => `00000000-0000-4000-8000-00000000000${n}`;
const human = (id: string, name: string) =>
  ({ id, tenant_id: "t1", type: "human", username: name.toLowerCase(), display_name: name, status: "active" }) as Identity;
const ann = human("u1", "Ann");
const bob = human("u2", "Bob");
const node = uuid(1);
const membership = (id: string, type: string, role: string, extra: object = {}) => ({
  id, identity_id: "u2", resource_type: type, role_keys: [role], ...extra,
});

/** Answers GETs from a table; "fail" is a 500 and "missing" a 404. Writes are recorded. */
function serve(role: string, override: Record<string, unknown> = {}) {
  const answers: Record<string, unknown> = {
    "/me": { identity: ann, memberships: [{ id: "mine", identity_id: "u1", resource_type: "tenant", role_keys: [role] }] },
    "/roles": [
      { key: "tenant_admin", name: "Tenant admin", permissions: ["view", "edit", "configure", "manage_permissions"] },
      { key: "viewer", name: "Viewer", permissions: ["view"] },
      { key: "runner", name: "Runner", permissions: ["view", "execute_automation"] },
    ],
    "/tenants/t1": { id: "t1", name: "Acme", slug: "acme", config: {} },
    "/workspaces": [{ id: "w1", name: "Engineering", status: "active" }],
    "/hierarchy/search": [
      { id: uuid(2), name: "Payments", workspace_id: "w1", path_names: ["Acme", "Core"] },
      { id: node, name: "Payments", workspace_id: "w1", path_names: ["Acme"] },
    ],
    [`/hierarchy-nodes/${node}/descendants`]: [{ id: node, name: "Payments" }, { id: "n5", name: "Ledger" }, { id: "n6", name: "Refunds" }],
    ...override,
  };
  const writes: { method: string; path: string; body: unknown }[] = [];
  const reads: string[] = [];
  vi.stubGlobal("fetch", vi.fn(async (url: string, init?: RequestInit) => {
    const path = String(url).replace(/^.*\/api\/v1/, "").replace(/\?.*$/, "");
    const method = init?.method ?? "GET";
    let data = answers[path] ?? [];
    if (method === "GET") reads.push(path);
    else {
      writes.push({ method, path, body: init?.body ? JSON.parse(String(init.body)) : undefined });
      data = answers[`${method} ${path}`] ?? {};
    }
    const status = data === "fail" ? 500 : data === "missing" ? 404 : 200;
    const body = status === 200 ? { data } : { data: { error: { code: "x", message: "server says no" } } };
    return new Response(JSON.stringify(body), { status, headers: { "Content-Type": "application/json" } });
  }));
  return { writes, reads };
}

const show = (ui: React.ReactElement) =>
  render(
    <QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}>
      <MemoryRouter>{ui}</MemoryRouter>
    </QueryClientProvider>,
  );

const pick = async (scope: string) => {
  fireEvent.change(await screen.findByLabelText("Where"), { target: { value: scope } });
};

afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
});

describe("the access list", () => {
  it("names roles and resources, links to them, and says what is gone or archived", async () => {
    serve("tenant_admin", {
      "/memberships": [
        membership("m1", "hierarchy_node", "viewer", { workspace_id: "w1", resource_id: node, resource: { name: "Payments", path: ["Engineering", "Acme"], archived: false } }),
        membership("m2", "board", "viewer", { workspace_id: "w1", resource_id: "b1", resource: { name: "Old board", path: ["Engineering"], archived: true } }),
        membership("m3", "hierarchy_node", "tenant_admin", { resource_id: uuid(9) }),
      ],
    });
    show(<AccessCard identity={bob} />);
    const [, first, second, third] = await screen.findAllByRole("row");
    expect(within(first).getByRole("link", { name: "Payments" }).getAttribute("href")).toBe(`/workspaces/w1/hierarchy?node=${node}`);
    expect(first.textContent).toContain("Engineering › Acme");
    await waitFor(() => expect(first.textContent).toContain("Viewer"));
    expect(second.textContent).toContain("Old boardarchived");
    expect(third.textContent).toContain("no longer exists");
    expect(screen.getByRole("heading", { name: "Access of Bob" })).toBeTruthy();
  });

  it("shows an error with a retry, and an empty list as such", async () => {
    serve("tenant_admin", { "/memberships": "fail" });
    show(<AccessCard identity={bob} />);
    expect((await screen.findByRole("alert")).textContent).toContain("could not be loaded. server says no");
    serve("tenant_admin");
    fireEvent.click(screen.getByRole("button", { name: "Retry" }));
    expect(await screen.findByText("Bob has no access yet.")).toBeTruthy();
  });
});

describe("giving access", () => {
  it("finds a node by name with the keyboard, says what it means, and grants it", async () => {
    const { writes } = serve("tenant_admin");
    const user = userEvent.setup();
    show(<AccessCard identity={bob} />);
    await pick("hierarchy_node");
    const box = screen.getByRole("combobox", { name: "Node" });
    await user.type(box, "pay");
    const options = await within(await screen.findByRole("listbox")).findAllByRole("option");
    expect(options.map((o) => o.textContent)).toEqual(["PaymentsEngineering › Acme › Core", "PaymentsEngineering › Acme"]);
    await user.keyboard("{ArrowDown}");
    expect(box.getAttribute("aria-activedescendant")).toBe(options[1].id);
    await user.keyboard("{Enter}");
    expect((box as HTMLInputElement).value).toBe("Payments");
    expect(writes).toEqual([]);

    await user.click(screen.getByRole("checkbox", { name: "Tenant admin" }));
    expect(await screen.findByText(
      "Bob will be able to see, edit and change settings on the node Payments (Engineering › Acme) and the 2 nodes below it: Ledger and Refunds. " +
      "Nodes added there later are included. Managing users and access is not included: that needs the role on the whole tenant.",
    )).toBeTruthy();
    await user.click(screen.getByRole("button", { name: "Grant" }));
    const done = await screen.findByText("Bob now has Tenant admin on Payments.");
    await waitFor(() => expect(document.activeElement).toBe(done));
    expect(writes).toEqual([{ method: "POST", path: "/memberships", body: {
      identity_id: "u2", resource_type: "hierarchy_node", resource_id: node, workspace_id: "w1", role_keys: ["tenant_admin"],
    } }]);
  });

  it("accepts a pasted id and says when nothing has it", async () => {
    serve("tenant_admin", {
      [`/boards/${uuid(3)}`]: { id: uuid(3), name: "Roadmap", workspace_id: "w1" },
      "/workspaces/w1": { id: "w1", name: "Engineering", status: "active" },
      [`/boards/${uuid(4)}`]: "missing",
    });
    show(<AccessCard identity={bob} />);
    await pick("board");
    const box = screen.getByRole("combobox", { name: "Board" });
    fireEvent.change(box, { target: { value: uuid(4) } });
    expect(await screen.findByText("No board has this id.")).toBeTruthy();
    fireEvent.change(box, { target: { value: uuid(3) } });
    fireEvent.click(await screen.findByRole("option", { name: /Roadmap/ }));
    expect((box as HTMLInputElement).value).toBe("Roadmap");
  });

  it("says that nothing matches, and offers a retry when the search fails", async () => {
    serve("tenant_admin", { "/hierarchy/search": [] });
    show(<AccessCard identity={bob} />);
    await pick("hierarchy_node");
    const box = screen.getByRole("combobox", { name: "Node" });
    fireEvent.change(box, { target: { value: "zzz" } });
    expect(await screen.findByText('No node matches "zzz".')).toBeTruthy();
    serve("tenant_admin", { "/hierarchy/search": "fail" });
    fireEvent.change(box, { target: { value: "pay" } });
    expect(await screen.findByText(/Could not search nodes/)).toBeTruthy();
    serve("tenant_admin");
    fireEvent.click(screen.getByRole("button", { name: "Retry" }));
    expect(await within(await screen.findByRole("listbox")).findAllByRole("option")).toHaveLength(2);
  });

  it("sends the person to what is missing", async () => {
    const { writes } = serve("tenant_admin");
    show(<AccessCard identity={bob} />);
    await pick("board");
    fireEvent.click(screen.getByRole("button", { name: "Grant" }));
    expect(document.activeElement).toBe(screen.getByRole("combobox", { name: "Board" }));
    expect(screen.getByText("Choose a board from the list.")).toBeTruthy();
    await pick("tenant");
    fireEvent.click(screen.getByRole("button", { name: "Grant" }));
    expect(screen.getByRole("alert").textContent).toBe("Choose at least one role.");
    expect(writes).toEqual([]);
  });

  it("does not offer a role that allows more than the granter may", async () => {
    serve("tenant_admin");
    show(<AccessCard identity={bob} />);
    const runner = await screen.findByRole("checkbox", { name: /Runner \(allows more than you may\)/ });
    expect((runner as HTMLInputElement).disabled).toBe(true);
    expect((screen.getByRole("checkbox", { name: "Viewer" }) as HTMLInputElement).disabled).toBe(false);
  });

  it("shows why the server refused, and moves focus there", async () => {
    serve("tenant_admin", { "POST /memberships": "fail" });
    show(<AccessCard identity={bob} />);
    fireEvent.click(await screen.findByRole("checkbox", { name: "Viewer" }));
    fireEvent.click(screen.getByRole("button", { name: "Grant" }));
    const alert = await screen.findByText("Nothing was granted. server says no");
    await waitFor(() => expect(document.activeElement).toBe(alert));
  });
});

describe("revoking", () => {
  const twice = [membership("m1", "tenant", "viewer"), membership("m2", "tenant", "viewer")];

  it("revokes one of several without a question", async () => {
    const { writes } = serve("tenant_admin", { "/memberships": twice });
    show(<AccessCard identity={bob} />);
    fireEvent.click((await screen.findAllByRole("button", { name: /^Revoke/ }))[1]);
    const done = await screen.findByText("Bob no longer has Viewer on the whole tenant.");
    await waitFor(() => expect(document.activeElement).toBe(done));
    expect(writes.map((w) => `${w.method} ${w.path}`)).toEqual(["DELETE /memberships/m2"]);
  });

  it("warns before the last one of a person", async () => {
    const { writes } = serve("tenant_admin", { "/memberships": twice.slice(0, 1) });
    show(<AccessCard identity={bob} />);
    fireEvent.click(await screen.findByRole("button", { name: /^Revoke/ }));
    expect(screen.getByRole("dialog").textContent).toContain("This is the only access Bob has. Without it, they can no longer open");
    fireEvent.click(screen.getByRole("button", { name: "Cancel" }));
    expect(writes).toEqual([]);
    fireEvent.click(screen.getByRole("button", { name: /^Revoke/ }));
    fireEvent.click(screen.getByRole("button", { name: "Revoke access" }));
    expect(await screen.findByText(/^Bob no longer has/)).toBeTruthy();
    expect(screen.queryByRole("dialog")).toBeNull();
    expect(writes).toHaveLength(1);
  });

  it("warns before your own administration, but not before a role that does not matter for it", async () => {
    serve("tenant_admin", { "/memberships": [membership("m1", "tenant", "tenant_admin"), membership("m2", "tenant", "viewer")] });
    show(<AccessCard identity={ann} />);
    fireEvent.click(await screen.findByRole("button", { name: "Revoke Tenant admin on the whole tenant" }));
    expect(screen.getByRole("dialog").textContent).toContain(
      "This is your own access. Without it you can no longer manage users and access or change settings, and you cannot give it back to yourself.",
    );
    fireEvent.click(screen.getByRole("button", { name: "Cancel" }));
    fireEvent.click(screen.getByRole("button", { name: "Revoke Viewer on the whole tenant" }));
    expect(await screen.findByText("Ann no longer has Viewer on the whole tenant.")).toBeTruthy();
  });
});

describe("without manage_permissions", () => {
  const needs = (text: RegExp) => screen.findByText((_, el) => el?.tagName === "P" && text.test(el.textContent ?? ""));

  it.each([["agents", <AgentsAdminPage key="a" />], ["settings", <SettingsPage key="s" />]] as const)(
    "the %s page asks nothing about somebody else that the server would refuse", async (name, page) => {
      const { reads } = serve("viewer", { "/identities": [bob, ann] });
      show(page);
      expect(await needs(/^Seeing or changing the access of somebody else needs the manage_permissions/)).toBeTruthy();
      if (name === "settings") expect(await needs(/^Seeing the credentials of somebody else/)).toBeTruthy();
      expect(reads).not.toContain("/memberships");
      expect(reads).not.toContain("/identities/u2/credentials");
      expect(screen.queryByRole("alert")).toBeNull();
    });

  it("shows your own access without the means to change it", async () => {
    serve("viewer", { "/memberships": [membership("m1", "tenant", "viewer")] });
    show(<AccessCard identity={ann} />);
    expect(await screen.findByText("Whole tenant")).toBeTruthy();
    expect(await needs(/^Changing memberships needs/)).toBeTruthy();
    expect(screen.queryByRole("button")).toBeNull();
  });
});
