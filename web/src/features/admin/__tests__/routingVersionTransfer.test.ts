import { beforeEach, describe, expect, it, vi } from "vitest";
import { setLocale } from "@/lib/locale";
import {
  applyRoutingImport,
  exportRoutingVersions,
  parseRoutingVersionExport,
  planRoutingImport,
  readRoutingVersions,
  routingVersionKey,
  RoutingVersion,
  serializeRoutingVersionExport,
} from "../routingVersionTransfer";

const SOURCE = { tenantId: "tenant-a", rulesetKey: "board-1" };
const TARGET = { tenantId: "tenant-b", rulesetKey: "board-2" };

const rule = (recipients = ["agent-1"]) => ({ priorities: ["critical"], recipients });

function version(name: string, overrides: Partial<RoutingVersion> = {}): RoutingVersion {
  return {
    id: `id-${name}`,
    name,
    rules: [rule()],
    createdAt: "2026-01-01T00:00:00Z",
    ...overrides,
  };
}

function seed(tenantId: string, rulesetKey: string, versions: RoutingVersion[]) {
  window.localStorage.setItem(routingVersionKey(tenantId, rulesetKey), JSON.stringify(versions));
}

beforeEach(() => window.localStorage.clear());

describe("export", () => {
  it("includes the source scope and every version field", () => {
    seed(SOURCE.tenantId, SOURCE.rulesetKey, [
      version("main", { pinned: true, labels: ["prod"], note: "keep", rules: [rule(["a", "b"])] }),
    ]);

    const data = exportRoutingVersions(SOURCE.tenantId, SOURCE.rulesetKey);

    expect(data.format).toBe("kanbanos.routing-versions");
    expect(data.version).toBe(1);
    expect(data.source).toEqual(SOURCE);
    expect(data.versions[0]).toMatchObject({ name: "main", pinned: true, labels: ["prod"], note: "keep" });
    expect(parseRoutingVersionExport(serializeRoutingVersionExport(data)).versions).toHaveLength(1);
  });

  it("rejects unsupported or malformed exports", () => {
    expect(() => parseRoutingVersionExport("{}")).toThrow(/Unsupported/);
    expect(() => parseRoutingVersionExport("not json")).toThrow(/valid JSON/);
    expect(() =>
      parseRoutingVersionExport(
        JSON.stringify({ format: "kanbanos.routing-versions", version: 1, source: SOURCE, versions: [{}] }),
      ),
    ).toThrow(/is invalid/);
    expect(() =>
      parseRoutingVersionExport(
        JSON.stringify({
          format: "kanbanos.routing-versions", version: 1, source: SOURCE,
          versions: [{ name: "bad", rules: [{}] }],
        }),
      ),
    ).toThrow(/recipients/);
  });

  it("ignores corrupt stored versions", () => {
    window.localStorage.setItem(
      routingVersionKey(SOURCE.tenantId, SOURCE.rulesetKey),
      JSON.stringify([null, { id: "x", name: "bad", rules: [{}] }, version("good")]),
    );
    expect(readRoutingVersions(SOURCE.tenantId, SOURCE.rulesetKey).map((entry) => entry.name)).toEqual(["good"]);
  });
});

describe("import modes", () => {
  it("round-trips losslessly and remaps ids into the target scope", () => {
    seed(SOURCE.tenantId, SOURCE.rulesetKey, [
      version("main", { pinned: true, labels: ["prod"], note: "keep" }),
      version("hotfix", { labels: ["urgent"] }),
    ]);
    const data = exportRoutingVersions(SOURCE.tenantId, SOURCE.rulesetKey);

    const result = applyRoutingImport(data, { ...TARGET, mode: "replace" });

    expect(result.ok).toBe(true);
    const imported = readRoutingVersions(TARGET.tenantId, TARGET.rulesetKey);
    expect(imported.map((entry) => entry.name)).toEqual(["main", "hotfix"]);
    expect(imported[0]).toMatchObject({ pinned: true, labels: ["prod"], note: "keep" });
    expect(imported[0].id).not.toBe(data.versions[0].id);
    expect(readRoutingVersions(SOURCE.tenantId, SOURCE.rulesetKey)).toHaveLength(2);
  });

  it("rename keeps existing versions and suffixes colliding imports", () => {
    seed(TARGET.tenantId, TARGET.rulesetKey, [version("main")]);
    const data = { ...exportRoutingVersions(SOURCE.tenantId, SOURCE.rulesetKey), versions: [version("main"), version("main")] };

    const result = applyRoutingImport(data, { ...TARGET, mode: "rename" });

    const names = readRoutingVersions(TARGET.tenantId, TARGET.rulesetKey).map((entry) => entry.name);
    expect(names).toContain("main");
    expect(names).toContain("main (imported)");
    expect(names).toContain("main (imported 2)");
    expect(result.plan.renamed).toHaveLength(2);
    expect(result.plan.conflicts.map((conflict) => conflict.kind)).toEqual(["name", "duplicate-in-import"]);
  });

  it("stores the same names whatever the display locale", () => {
    const data = { ...exportRoutingVersions(SOURCE.tenantId, SOURCE.rulesetKey), versions: [1, 2, 3].map(() => version("main")) };
    setLocale("ar-EG"); // writes digits as ١٢٣
    try {
      const plan = planRoutingImport(data, { ...TARGET, mode: "rename" });
      expect(plan.added).toEqual(["main", "main (imported)", "main (imported 2)"]);
    } finally {
      setLocale(null);
    }
  });

  it("merge folds the import into the existing version", () => {
    seed(TARGET.tenantId, TARGET.rulesetKey, [
      version("main", { id: "existing", labels: ["a"], note: "old", pinned: false }),
    ]);
    const data = {
      ...exportRoutingVersions(SOURCE.tenantId, SOURCE.rulesetKey),
      versions: [version("main", { labels: ["b"], note: "new", pinned: true, rules: [rule(["agent-9"])] })],
    };

    const result = applyRoutingImport(data, { ...TARGET, mode: "merge" });

    const versions = readRoutingVersions(TARGET.tenantId, TARGET.rulesetKey);
    expect(versions).toHaveLength(1);
    expect(versions[0]).toMatchObject({ id: "existing", labels: ["a", "b"], note: "new", pinned: true });
    expect(versions[0].rules[0].recipients).toEqual(["agent-9"]);
    expect(result.plan.merged).toEqual(["main"]);
  });

  it("replace drops the existing set and reports it as destructive", () => {
    seed(TARGET.tenantId, TARGET.rulesetKey, [version("old-a"), version("old-b")]);
    const data = { ...exportRoutingVersions(SOURCE.tenantId, SOURCE.rulesetKey), versions: [version("new")] };

    const result = applyRoutingImport(data, { ...TARGET, mode: "replace" });

    expect(readRoutingVersions(TARGET.tenantId, TARGET.rulesetKey).map((entry) => entry.name)).toEqual(["new"]);
    expect(result.plan.replaced).toEqual(expect.arrayContaining(["old-a", "old-b"]));
    expect(result.plan.added).toContain("new");
    expect(result.plan.conflicts.filter((conflict) => conflict.kind === "destructive")).toHaveLength(2);
  });

  it("caps imports while keeping pinned versions", () => {
    const versions = Array.from({ length: 12 }, (_, i) =>
      version(`v${i + 1}`, { pinned: i === 11 }),
    );
    const data = { ...exportRoutingVersions(SOURCE.tenantId, SOURCE.rulesetKey), versions };

    const result = applyRoutingImport(data, { ...TARGET, mode: "replace" });

    const imported = readRoutingVersions(TARGET.tenantId, TARGET.rulesetKey);
    expect(imported).toHaveLength(10);
    expect(imported.some((entry) => entry.name === "v12")).toBe(true);
    expect(result.plan.evicted).toEqual(["v10", "v11"]);
  });
});

describe("dry run and rollback", () => {
  it("does not write during a dry run", () => {
    seed(TARGET.tenantId, TARGET.rulesetKey, [version("main")]);
    const before = window.localStorage.getItem(routingVersionKey(TARGET.tenantId, TARGET.rulesetKey));
    const data = { ...exportRoutingVersions(SOURCE.tenantId, SOURCE.rulesetKey), versions: [version("new")] };

    const plan = planRoutingImport(data, { ...TARGET, mode: "replace" });

    expect(plan.versions.map((entry) => entry.name)).toEqual(["new"]);
    expect(window.localStorage.getItem(routingVersionKey(TARGET.tenantId, TARGET.rulesetKey))).toBe(before);
  });

  it("rolls back when writing the imported versions fails", () => {
    const existing = [version("main")];
    seed(TARGET.tenantId, TARGET.rulesetKey, existing);
    const data = { ...exportRoutingVersions(SOURCE.tenantId, SOURCE.rulesetKey), versions: [version("new")] };
    const setItem = vi.spyOn(Storage.prototype, "setItem").mockImplementationOnce(() => {
      throw new Error("quota exceeded");
    });

    const result = applyRoutingImport(data, { ...TARGET, mode: "replace" });

    setItem.mockRestore();
    expect(result.ok).toBe(false);
    expect(result.error).toBeInstanceOf(Error);
    const restored = readRoutingVersions(TARGET.tenantId, TARGET.rulesetKey);
    expect(restored).toHaveLength(1);
    expect(restored[0]).toMatchObject(existing[0]);
  });
});
