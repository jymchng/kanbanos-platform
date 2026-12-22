import { beforeEach, describe, expect, it, vi } from "vitest";
import {
  cloneRoutingRules,
  diffRoutingRules,
  MAX_ROUTING_VERSIONS,
  readRoutingVersions,
  routingVersionKey,
  restoreRoutingVersion,
  RoutingRule,
  saveRoutingVersion,
} from "../routingVersions";

const rule = (overrides: Partial<RoutingRule> = {}): RoutingRule => ({
  priorities: ["critical"],
  recipients: ["agent-1"],
  ...overrides,
});

const TENANT = "tenant-a";
const KEY = "automation-1";

beforeEach(() => window.localStorage.clear());

describe("cloneRoutingRules", () => {
  it("returns a deep copy", () => {
    const source = [rule()];
    const copy = cloneRoutingRules(source);
    copy[0].recipients?.push("agent-2");
    expect(source[0].recipients).toEqual(["agent-1"]);
    expect(copy[0].recipients).toEqual(["agent-1", "agent-2"]);
  });
});

describe("saveRoutingVersion", () => {
  it("stores named versions scoped by tenant and ruleset", () => {
    saveRoutingVersion({ tenantId: TENANT, rulesetKey: KEY, name: "main", rules: [rule()] });

    expect(readRoutingVersions(TENANT, KEY)).toHaveLength(1);
    expect(readRoutingVersions("tenant-b", KEY)).toEqual([]);
    expect(readRoutingVersions(TENANT, "other")).toEqual([]);
  });

  it("caps history and drops the oldest versions", () => {
    for (let i = 1; i <= MAX_ROUTING_VERSIONS + 2; i += 1) {
      saveRoutingVersion({ tenantId: TENANT, rulesetKey: KEY, name: `v${i}`, rules: [rule()] });
    }

    const versions = readRoutingVersions(TENANT, KEY);
    expect(versions).toHaveLength(MAX_ROUTING_VERSIONS);
    expect(versions[0].name).toBe(`v${MAX_ROUTING_VERSIONS + 2}`);
    expect(versions.some((version) => version.name === "v1")).toBe(false);
  });

  it("preserves transfer metadata and the id when upserting", () => {
    window.localStorage.setItem(
      routingVersionKey(TENANT, KEY),
      JSON.stringify([
        { id: "keep-id", name: "main", rules: [], createdAt: "2026-01-01T00:00:00Z", pinned: true, labels: ["prod"], note: "keep" },
      ]),
    );
    saveRoutingVersion({ tenantId: TENANT, rulesetKey: KEY, name: "main", rules: [rule()] });
    const [saved] = readRoutingVersions(TENANT, KEY);
    expect(saved.id).toBe("keep-id");
    expect(saved).toMatchObject({ pinned: true, labels: ["prod"], note: "keep" });
  });

  it("upserts by name", () => {
    saveRoutingVersion({ tenantId: TENANT, rulesetKey: KEY, name: "main", rules: [rule()] });
    saveRoutingVersion({
      tenantId: TENANT,
      rulesetKey: KEY,
      name: "main",
      rules: [rule({ recipients: ["agent-9"] })],
    });

    const versions = readRoutingVersions(TENANT, KEY);
    expect(versions).toHaveLength(1);
    expect(versions[0].rules[0].recipients).toEqual(["agent-9"]);
  });
});

describe("diffRoutingRules", () => {
  it("reports position, changed fields, additions and removals", () => {
    const rows = diffRoutingRules(
      [rule(), rule({ priorities: ["low"] })],
      [rule({ priorities: ["high"], recipients: ["agent-2"] })],
    );

    expect(rows).toHaveLength(2);
    expect(rows[0]).toMatchObject({ index: 0, kind: "changed", fields: ["priorities", "recipients"] });
    expect(rows[1]).toMatchObject({ index: 1, kind: "removed" });
  });

  it("marks identical rules as same and detects a reorder", () => {
    const a = rule();
    const b = rule({ priorities: ["low"] });
    expect(diffRoutingRules([a], [a])[0].kind).toBe("same");
    expect(diffRoutingRules([a, b], [b, a]).map((row) => row.kind)).toEqual(["changed", "changed"]);
  });
});

describe("restoreRoutingVersion", () => {
  it("persists the version rules atomically", async () => {
    saveRoutingVersion({ tenantId: TENANT, rulesetKey: KEY, name: "good", rules: [rule({ recipients: ["agent-7"] })] });
    const version = readRoutingVersions(TENANT, KEY)[0];
    const persist = vi.fn();

    const result = await restoreRoutingVersion({
      tenantId: TENANT,
      rulesetKey: KEY,
      versionId: version.id,
      currentRules: [rule()],
      persist,
    });

    expect(result.ok).toBe(true);
    expect(persist).toHaveBeenCalledWith([rule({ recipients: ["agent-7"] })]);
    expect(result.rules).toEqual([rule({ recipients: ["agent-7"] })]);
  });

  it("fails without persisting when the version is gone", async () => {
    const persist = vi.fn();
    const current = [rule()];

    const result = await restoreRoutingVersion({
      tenantId: TENANT,
      rulesetKey: KEY,
      versionId: "missing",
      currentRules: current,
      persist,
    });

    expect(result.ok).toBe(false);
    expect(result.rules).toBe(current);
    expect(persist).not.toHaveBeenCalled();
  });

  it("rolls back when persisting fails", async () => {
    saveRoutingVersion({ tenantId: TENANT, rulesetKey: KEY, name: "broken", rules: [rule()] });
    const version = readRoutingVersions(TENANT, KEY)[0];
    const historyBefore = readRoutingVersions(TENANT, KEY);
    const current = [rule({ recipients: ["current"] })];

    const result = await restoreRoutingVersion({
      tenantId: TENANT,
      rulesetKey: KEY,
      versionId: version.id,
      currentRules: current,
      persist: vi.fn().mockRejectedValue(new Error("network down")),
    });

    expect(result.ok).toBe(false);
    expect(result.rules).toBe(current);
    expect(result.error).toBeInstanceOf(Error);
    expect(readRoutingVersions(TENANT, KEY)).toEqual(historyBefore);
  });

  it("persists the previous rules back when writing history fails", async () => {
    saveRoutingVersion({ tenantId: TENANT, rulesetKey: KEY, name: "target", rules: [rule({ recipients: ["target"] })] });
    const version = readRoutingVersions(TENANT, KEY)[0];
    const current = [rule({ recipients: ["current"] })];
    const persist = vi.fn().mockResolvedValue(undefined);
    const setItem = vi.spyOn(Storage.prototype, "setItem").mockImplementationOnce(() => {
      throw new Error("quota exceeded");
    });

    const result = await restoreRoutingVersion({
      tenantId: TENANT,
      rulesetKey: KEY,
      versionId: version.id,
      currentRules: current,
      persist,
    });

    setItem.mockRestore();
    expect(result.ok).toBe(false);
    expect(persist).toHaveBeenNthCalledWith(1, [rule({ recipients: ["target"] })]);
    expect(persist).toHaveBeenNthCalledWith(2, current);
  });
});
