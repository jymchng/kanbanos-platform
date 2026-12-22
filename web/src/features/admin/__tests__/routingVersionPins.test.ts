import { beforeEach, describe, expect, it } from "vitest";
import {
  diffFromPinnedBaseline,
  MAX_ROUTING_VERSIONS,
  normalizeRoutingVersions,
  readRoutingVersions,
  routingVersionKey,
  RoutingRule,
  saveRoutingVersion,
  setRoutingVersionPinned,
  updateRoutingVersionMeta,
} from "../routingVersionPins";

const TENANT = "tenant-a";
const KEY = "automation-1";

const rule = (overrides: Partial<RoutingRule> = {}): RoutingRule => ({
  priorities: ["critical"],
  recipients: ["agent-1"],
  ...overrides,
});

function saveMany(names: string[]) {
  for (const name of names) saveRoutingVersion({ tenantId: TENANT, rulesetKey: KEY, name, rules: [rule()] });
}

function byName(name: string) {
  return readRoutingVersions(TENANT, KEY).find((version) => version.name === name);
}

beforeEach(() => window.localStorage.clear());

describe("pinned eviction", () => {
  it("never evicts a pinned version when the cap is reached", () => {
    saveMany(Array.from({ length: MAX_ROUTING_VERSIONS }, (_, i) => `v${i + 1}`));
    setRoutingVersionPinned(TENANT, KEY, byName("v1")!.id, true);

    saveMany(["v11", "v12"]);

    const versions = readRoutingVersions(TENANT, KEY);
    expect(versions).toHaveLength(MAX_ROUTING_VERSIONS);
    expect(versions.some((version) => version.name === "v1")).toBe(true);
    expect(versions.some((version) => version.name === "v2")).toBe(false);
    expect(versions.some((version) => version.name === "v12")).toBe(true);
  });

  it("drops a new unpinned version when every slot is pinned", () => {
    saveMany(Array.from({ length: MAX_ROUTING_VERSIONS }, (_, i) => `v${i + 1}`));
    for (const version of readRoutingVersions(TENANT, KEY)) {
      setRoutingVersionPinned(TENANT, KEY, version.id, true);
    }

    saveMany(["overflow"]);

    const versions = readRoutingVersions(TENANT, KEY);
    expect(versions).toHaveLength(MAX_ROUTING_VERSIONS);
    expect(versions.some((version) => version.name === "overflow")).toBe(false);
    expect(versions.every((version) => version.pinned)).toBe(true);
  });

  it("keeps a pinned version across many later saves", () => {
    saveMany(["anchor"]);
    setRoutingVersionPinned(TENANT, KEY, byName("anchor")!.id, true);
    saveMany(Array.from({ length: MAX_ROUTING_VERSIONS + 3 }, (_, i) => `later-${i}`));

    expect(byName("anchor")).toBeDefined();
    expect(readRoutingVersions(TENANT, KEY)).toHaveLength(MAX_ROUTING_VERSIONS);
  });
});

describe("labels and notes", () => {
  it("normalizes and persists labels per tenant and ruleset", () => {
    saveRoutingVersion({
      tenantId: TENANT,
      rulesetKey: KEY,
      name: "release",
      rules: [rule()],
      labels: ["prod", "prod", " hotfix "],
      note: "  shipped  ",
    });

    const saved = byName("release")!;
    expect(saved.labels).toEqual(["prod", "hotfix"]);
    expect(saved.note).toBe("shipped");

    updateRoutingVersionMeta(TENANT, KEY, saved.id, { labels: ["rollback"], note: "kept for audit" });
    expect(byName("release")!.labels).toEqual(["rollback"]);
    expect(byName("release")!.note).toBe("kept for audit");
    expect(readRoutingVersions("tenant-b", KEY)).toEqual([]);
  });
});

describe("diffFromPinnedBaseline", () => {
  it("returns null when nothing is pinned", () => {
    saveMany(["v1"]);
    expect(diffFromPinnedBaseline(readRoutingVersions(TENANT, KEY), [rule()])).toBeNull();
  });

  it("diffs the current rules against the pinned baseline", () => {
    saveRoutingVersion({ tenantId: TENANT, rulesetKey: KEY, name: "base", rules: [rule()] });
    setRoutingVersionPinned(TENANT, KEY, byName("base")!.id, true);

    const diff = diffFromPinnedBaseline(readRoutingVersions(TENANT, KEY), [
      rule({ recipients: ["agent-2"] }),
      rule({ priorities: ["low"] }),
    ]);

    expect(diff?.baseline.name).toBe("base");
    expect(diff?.rows.map((row) => row.kind)).toEqual(["changed", "added"]);
    expect(diff?.rows[0].fields).toEqual(["recipients"]);
  });

  it("honours an explicit pinned baseline", () => {
    saveRoutingVersion({ tenantId: TENANT, rulesetKey: KEY, name: "first", rules: [rule()] });
    saveRoutingVersion({ tenantId: TENANT, rulesetKey: KEY, name: "second", rules: [rule({ priorities: ["low"] })] });
    setRoutingVersionPinned(TENANT, KEY, byName("first")!.id, true);
    setRoutingVersionPinned(TENANT, KEY, byName("second")!.id, true);

    const diff = diffFromPinnedBaseline(readRoutingVersions(TENANT, KEY), [rule()], byName("second")!.id);

    expect(diff?.baseline.name).toBe("second");
    expect(diff?.rows[0].fields).toEqual(["priorities"]);
  });
});

describe("stored version validation", () => {
  it("drops corrupt entries instead of crashing the panel", () => {
    const valid = {
      id: "ok", name: "keep", rules: [rule()], createdAt: "2026-01-01T00:00:00Z",
      pinned: true, labels: ["prod", 7], note: "note",
    };
    const normalized = normalizeRoutingVersions([
      null,
      "nope",
      { id: "bad-rules", name: "bad", rules: [{}] },
      { id: "bad-rule-type", name: "bad", rules: [{ recipients: "agent-1" }] },
      { id: "ok", name: "keep", rules: "nope" },
      valid,
      { ...valid, name: "duplicate id" },
    ]);
    expect(normalized).toHaveLength(1);
    expect(normalized[0].id).toBe("ok");
    expect(normalized[0].pinned).toBe(true);
    expect(normalized[0].labels).toEqual(["prod"]);
  });

  it("reads corrupt storage as an empty history", () => {
    window.localStorage.setItem(routingVersionKey(TENANT, KEY), JSON.stringify([null, { id: "x" }]));
    expect(readRoutingVersions(TENANT, KEY)).toEqual([]);
    window.localStorage.setItem(routingVersionKey(TENANT, KEY), "{not json");
    expect(readRoutingVersions(TENANT, KEY)).toEqual([]);
  });
});
