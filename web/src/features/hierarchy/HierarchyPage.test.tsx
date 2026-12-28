import { cleanup, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { MemoryRouter } from "react-router-dom";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import * as api from "@/lib/api";
import { wsClient } from "@/lib/ws";
import HierarchyPage from "./HierarchyPage";

vi.mock("@/lib/api", async (importOriginal) => ({
  ...(await importOriginal<typeof import("@/lib/api")>()),
  listWorkspaces: vi.fn(async () => ({ items: [{ id: "w1", name: "Main" }] })),
  listNodeTypes: vi.fn(async () => ({ items: [{ key: "folder", label_singular: "Folder", is_container: true }] })),
  listHierarchyChildren: vi.fn(async () => []),
  getHierarchyAncestors: vi.fn(async () => []),
  getHierarchyDescendants: vi.fn(async () => []),
  searchHierarchy: vi.fn(),
}));

const node = (id: string, parents: string[], position = 0) => ({
  id, name: `Node ${id}`, workspace_id: "w1", schema_id: "s1", node_type_key: "folder", metadata: {},
  parent_id: parents.at(-1) ?? null, depth: parents.length, position, path: `/${[...parents, id].join("/")}/`,
});
// root > left > moving > child, and root > right > inner
const before = [node("root", []), node("left", ["root"]), node("right", ["root"], 1), node("moving", ["root", "left"]),
  node("inner", ["root", "right"]), node("child", ["root", "left", "moving"])];
const after = [...before.slice(0, 3), node("inner", ["root", "right"]), node("moving", ["root", "right", "inner"]),
  node("child", ["root", "right", "inner", "moving"])];

let stored = before;
let moveAnswer: () => Response;

beforeEach(() => {
  stored = before;
  vi.mocked(api.searchHierarchy).mockImplementation(async () => ({ items: stored }) as never);
  vi.stubGlobal("fetch", vi.fn(async (url: string) =>
    url.endsWith("/move") ? moveAnswer() : new Response(JSON.stringify({ data: [] }))));
});
afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
});

const row = (name: string) =>
  [...document.querySelectorAll<HTMLElement>("li button")].find((b) => b.textContent === `Folder${name}`);
const toggle = (name: string) =>
  fireEvent.click(within(row(name)!.parentElement!).getByRole("button", { name: /Expand|Collapse/ }));

async function openMoveDialog() {
  render(<MemoryRouter><HierarchyPage /></MemoryRouter>);
  await waitFor(() => expect(row("Node left")).toBeTruthy(), { timeout: 5000 });
  toggle("Node left");
  toggle("Node moving");
  expect(row("Node child")).toBeTruthy();
  fireEvent.click(row("Node moving")!);
  fireEvent.click(screen.getByRole("button", { name: "Move" }));
  const dialog = await screen.findByRole("dialog");
  fireEvent.click(await within(dialog).findByRole("radio", { name: /Node inner/ }));
  fireEvent.click(within(dialog).getByRole("button", { name: "Move" }));
  return dialog;
}

it("shows why the server refused a move and keeps the dialog as it was", async () => {
  moveAnswer = () => new Response(JSON.stringify({ data: { error: { message: "cannot move a node under an archived node" } } }), { status: 409 });
  const dialog = await openMoveDialog();
  expect((await within(dialog).findByRole("alert")).textContent).toBe("cannot move a node under an archived node");
  expect(within(dialog).getByRole<HTMLInputElement>("radio", { name: /Node inner/ }).checked).toBe(true);
  expect(row("Node child")).toBeTruthy();
});

it("shows the node at its new place and keeps selection and open branches", async () => {
  moveAnswer = () => {
    stored = after;
    return new Response(JSON.stringify({ data: { moved_node_ids: 1 } }));
  };
  await openMoveDialog();
  await screen.findByText('Node "Node moving" moved.');
  await waitFor(() => expect(row("Node child")).toBeTruthy());
  expect(screen.queryByRole("dialog")).toBeNull();
  expect(row("Node inner")!.closest("li")!.contains(row("Node moving")!)).toBe(true);
  expect(screen.getByRole("heading", { name: "Node moving" })).toBeTruthy();
});

it("keeps the tree when reloading it after a move fails", async () => {
  moveAnswer = () => {
    vi.mocked(api.searchHierarchy).mockRejectedValue(new Error("server unavailable"));
    return new Response(JSON.stringify({ data: { moved_node_ids: 1 } }));
  };
  await openMoveDialog();
  expect((await screen.findByRole("alert")).textContent).toBe("server unavailable");
  expect(row("Node child")).toBeTruthy();
});

it("follows a node that someone else moves in this workspace", async () => {
  let deliver: Parameters<typeof wsClient.onEvent>[0] = () => {};
  vi.spyOn(wsClient, "onEvent").mockImplementation((listener) => {
    deliver = listener;
    return () => {};
  });
  const subscribe = vi.spyOn(wsClient, "subscribe");
  render(<MemoryRouter><HierarchyPage /></MemoryRouter>);
  await waitFor(() => expect(row("Node right")).toBeTruthy(), { timeout: 5000 });
  expect(subscribe).toHaveBeenLastCalledWith(["project"]);
  toggle("Node right");
  toggle("Node left");
  expect(row("Node moving")).toBeTruthy();
  stored = after;
  vi.mocked(api.searchHierarchy).mockClear();

  deliver({ type: "hierarchy.node.moved", workspace_id: "w2", aggregate_id: "x" });
  deliver({ type: "task.updated", workspace_id: "w1", aggregate_id: "t" });
  await new Promise((resolve) => setTimeout(resolve, 300));
  expect(api.searchHierarchy).not.toHaveBeenCalled();

  deliver({ type: "hierarchy.node.moved", workspace_id: "w1", aggregate_id: "moving" });
  await waitFor(() => expect(row("Node moving")).toBeUndefined(), { timeout: 5000 });
  toggle("Node inner");
  expect(row("Node inner")!.closest("li")!.contains(row("Node moving")!)).toBe(true);
  vi.restoreAllMocks();
});

it("opens on the node that a link names, with the nodes above it expanded", async () => {
  render(<MemoryRouter initialEntries={["/?node=child"]}><HierarchyPage /></MemoryRouter>);
  await waitFor(() => expect(row("Node child")).toBeTruthy(), { timeout: 5000 });
  expect(screen.getByRole("heading", { name: "Node child" })).toBeTruthy();
  expect(row("Node inner")).toBeUndefined();
});

it("shows a node whose parents may not be read, and names those Hidden", async () => {
  stored = [node("inner", ["root", "right"]), node("deep", ["root", "right", "inner"])];
  vi.mocked(api.getHierarchyAncestors).mockResolvedValue([
    { id: "root", hidden: true }, { id: "right", name: "Node right" },
  ] as never);
  render(<MemoryRouter><HierarchyPage /></MemoryRouter>);
  await waitFor(() => expect(row("Node inner")).toBeTruthy(), { timeout: 5000 });
  expect(row("Node deep")).toBeTruthy(); // its branch is open, like that of a root
  const path = (await screen.findByText("Path:")).parentElement!;
  expect(path.textContent).toBe("Path:Hidden/Node right/Node inner");
});
