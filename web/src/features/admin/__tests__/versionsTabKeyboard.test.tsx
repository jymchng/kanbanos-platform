import { render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, beforeEach, expect, it, vi } from "vitest";

vi.mock("../tenantPermission", () => ({ useMayAdminister: () => true, NeedsPermission: () => null }));
vi.mock("@/lib/api", async (importOriginal) => ({
  ...(await importOriginal<typeof import("@/lib/api")>()),
  listConfigs: vi.fn(async () => ({ items: [{ id: "c1", key: "main", name: "Main", status: "published" }] })),
  getConfigEffective: vi.fn(async () => ({})),
}));

import HierarchyDesignerPage from "../HierarchyDesignerPage";
import WorkflowDesignerPage from "../WorkflowDesignerPage";

const versions = [
  { id: "v1", version: 1, status: "published", document: { name: "Doc", states: [], transitions: [], node_types: [], relationships: [] } },
];

beforeEach(() => {
  vi.stubGlobal("fetch", vi.fn(async () => new Response(JSON.stringify({ data: versions }))));
});
afterEach(() => {
  vi.unstubAllGlobals();
});

it.each([
  ["hierarchy", HierarchyDesignerPage],
  ["workflow", WorkflowDesignerPage],
])("shows a %s version's document from the keyboard", async (_name, Page) => {
  render(<Page />);
  // The tabs are replaced once while the definition loads; wait for the editor.
  await screen.findByRole("button", { name: /^Add (relationship|transition)$/ }, { timeout: 10_000 });
  await userEvent.click(await screen.findByRole("button", { name: /^versions/i }));
  const toggle = await screen.findByRole("button", { name: "v1" });
  expect(toggle.getAttribute("aria-expanded")).toBe("false");
  toggle.focus();
  await userEvent.keyboard("{Enter}");
  expect(toggle.getAttribute("aria-expanded")).toBe("true");
  expect(screen.getByText(/"name": "Doc"/)).toBeTruthy();
  await userEvent.keyboard(" ");
  expect(toggle.getAttribute("aria-expanded")).toBe("false");
}, 20_000);
