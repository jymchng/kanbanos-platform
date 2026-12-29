import { readdirSync, readFileSync } from "node:fs";
import path from "node:path";
import { Suspense, type ComponentType } from "react";
import { fireEvent, render, screen } from "@testing-library/react";
import { beforeEach, expect, it, vi } from "vitest";
import { ErrorBoundary } from "@/components/feedback/ErrorBoundary";
import { lazyPart } from "../lazyPart";

beforeEach(() => { vi.spyOn(console, "error").mockImplementation(() => undefined); });

interface Props { onClose?: () => void }

function show(load: () => Promise<{ default: ComponentType<Props> }>, props: Props) {
  const Part = lazyPart(load);
  render(<ErrorBoundary><textarea aria-label="Comment" defaultValue="draft" /><Suspense fallback="Loading"><Part {...props} /></Suspense></ErrorBoundary>);
}

it.each([
  "Failed to fetch dynamically imported module: http://x/assets/SettingsPage-1.js",
  "error loading dynamically imported module: http://x/assets/SettingsPage-1.js",
  "Importing a module script failed.",
  "Unable to preload CSS for /assets/SettingsPage-1.css",
])("offers a reload in place of a page whose file is gone: %s", async (message) => {
  const load = vi.fn(() => Promise.reject(new TypeError(message)));
  show(load, {});
  expect((await screen.findByRole("alert")).textContent).toMatch(/could not be loaded/);
  expect(screen.getByRole("button", { name: "Reload" })).toBeTruthy();
  // What is around it stays, and it is not tried again in a loop.
  expect(screen.getByLabelText("Comment")).toBeTruthy();
  expect(load).toHaveBeenCalledTimes(1);
});

it("offers it in a dialog that can be closed, without focus on the button", async () => {
  const onClose = vi.fn();
  show(() => Promise.reject(new TypeError("Importing a module script failed.")), { onClose });
  expect(await screen.findByRole("dialog", { name: "Reload needed" })).toBeTruthy();
  expect(document.activeElement?.textContent).toMatch(/could not be loaded/);
  fireEvent.keyDown(window, { key: "Escape" });
  expect(onClose).toHaveBeenCalled();
});

it("leaves mistakes in the code to the error boundary", async () => {
  show(() => Promise.reject(new TypeError("x is not a function")), {});
  expect(await screen.findByText("This view crashed")).toBeTruthy();
});

it("is used for everything that is loaded later", () => {
  const src = path.resolve(__dirname, "../..");
  const direct = readdirSync(src, { recursive: true, encoding: "utf8" })
    .filter((file) => /\.tsx?$/.test(file) && !file.includes(".test.") && !file.endsWith("lazyPart.tsx"))
    .filter((file) => /\blazy\(/.test(readFileSync(path.join(src, file), "utf8")));
  expect(direct).toEqual([]);
});
