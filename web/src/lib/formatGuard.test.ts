import { readdirSync, readFileSync } from "node:fs";
import { join, relative } from "node:path";
import { describe, expect, it } from "vitest";

const ROOT = join(__dirname, "..");
const HELPERS = ["lib/format.ts", "lib/locale.ts"];
const DIRECT = /\.toLocale(?:Date|Time)?String\s*\(|\bnew\s+Intl\.|\bIntl\.\w+\s*\(/;

function sources(dir: string): string[] {
  return readdirSync(dir, { withFileTypes: true }).flatMap((entry) => {
    const path = join(dir, entry.name);
    if (entry.isDirectory()) return sources(path);
    return /\.tsx?$/.test(entry.name) && !/\.test\.tsx?$/.test(entry.name) ? [path] : [];
  });
}

describe("formatting guard", () => {
  it("recognizes direct formatting", () => {
    expect(DIRECT.test("date.toLocaleString()")).toBe(true);
    expect(DIRECT.test("date.toLocaleDateString(undefined, {})")).toBe(true);
    expect(DIRECT.test("new Intl.NumberFormat()")).toBe(true);
    expect(DIRECT.test("Intl.DateTimeFormat()")).toBe(true);
    expect(DIRECT.test("a.localeCompare(b)")).toBe(false);
  });

  it("allows toLocale*String and Intl only in the shared helper", () => {
    const files = sources(ROOT).map((path) => relative(ROOT, path).split("\\").join("/"));
    expect(files).toEqual(expect.arrayContaining(HELPERS));
    const offenders = files.filter(
      (file) => !HELPERS.includes(file) && DIRECT.test(readFileSync(join(ROOT, file), "utf8")),
    );
    expect(offenders, "use the helpers in src/lib/format.ts so the tenant locale applies").toEqual([]);
  });

  it("makes memoized components that format values follow the locale", () => {
    const offenders = sources(ROOT)
      .map((path) => [relative(ROOT, path), readFileSync(path, "utf8")] as const)
      .filter(([, code]) => /\bmemo\(/.test(code) && code.includes('@/lib/format"') && !code.includes("useLocale("))
      .map(([file]) => file);
    expect(offenders, "memo() stops the page's re-render: call useLocale() inside the component").toEqual([]);
  });

  it("loads every page of the shell through localizedPage", () => {
    const app = readFileSync(join(ROOT, "App.tsx"), "utf8");
    expect(app.match(/= lazyPart\(.*/g)).toEqual([expect.stringContaining("LoginPage")]);
  });
});
