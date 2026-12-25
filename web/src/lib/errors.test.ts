import { readdirSync, readFileSync } from "node:fs";
import { join, relative } from "node:path";
import { describe, expect, it } from "vitest";
import { errField, errText, errTextWithCode, toApiError } from "./errors";

const refused = toApiError(409, { data: { error: { code: "conflict", message: "key is taken", details: { field: "key" } } } });

describe("server errors", () => {
  it("reads the reason, the code and the field", () => {
    expect(errText(refused)).toBe("key is taken");
    expect(errTextWithCode(refused, "Failed")).toBe("key is taken (conflict)");
    expect(errField(refused)).toBe("key");
  });

  it("falls back when there is no reason", () => {
    expect(errText(toApiError(502, null))).toBe("Request failed (502)");
    expect(errText(new Error("offline"), "Failed")).toBe("offline");
    expect(errText(undefined, "Failed")).toBe("Failed");
    expect(errText(null, "")).toBe("");
    expect(errField(new Error("offline"))).toBeNull();
    expect(errField(toApiError(500, { data: { error: { message: "x", details: null } } }))).toBeNull();
  });
});

// Pages call the API through lib/api.ts and show errors through lib/errors.ts.
const ROOT = join(__dirname, "..");
const HELPER = "lib/errors.ts";
// The two event streams need the raw response; they show no server reason.
const MAY_FETCH = ["lib/api.ts", "features/notifications/notificationHooks.ts", "features/agent/AgentEventsPage.tsx"];
const FETCH = /(?<![\w.])fetch\(/;
const COPY = /\berror\?*\.message\?*\s*\?\?|function (?:err|error)(?:Text|Message)\w*\(|Request failed \(/;

function sources(dir: string): string[] {
  return readdirSync(dir, { withFileTypes: true }).flatMap((entry) => {
    const path = join(dir, entry.name);
    if (entry.isDirectory()) return sources(path);
    return /\.tsx?$/.test(entry.name) && !/\.test\.tsx?$/.test(entry.name) ? [path] : [];
  });
}

describe("error guard", () => {
  const offenders = (pattern: RegExp, allowed: string[]) =>
    sources(ROOT)
      .map((path) => relative(ROOT, path).split("\\").join("/"))
      .filter((file) => !allowed.includes(file) && pattern.test(readFileSync(join(ROOT, file), "utf8")));

  it("recognizes a copy", () => {
    expect(FETCH.test("const res = await fetch(`/api/v1${path}`)")).toBe(true);
    expect(FETCH.test("query.refetch()")).toBe(false);
    expect(COPY.test("payload?.error?.message ?? `Request failed (${res.status})`")).toBe(true);
    expect(COPY.test("function errText(e: unknown): string {")).toBe(true);
    expect(COPY.test("error.message")).toBe(false);
  });

  it("keeps requests in lib/api.ts", () => {
    expect(offenders(FETCH, MAY_FETCH), "use call() or a typed helper of lib/api.ts").toEqual([]);
  });

  it("keeps reading errors in lib/errors.ts", () => {
    expect(offenders(COPY, [HELPER]), "use errText() of lib/errors.ts").toEqual([]);
  });
});
