import { describe, expect, it } from "vitest";
import {
  applyRoutingImport,
  exportRoutingRules,
  hasImportErrors,
  ImportedRule,
  parseRoutingImport,
  previewRoutingConflicts,
} from "../routingImportExport";

const id = (n: number) => `a1000000-0000-4000-8000-00000000000${n}`;

const rule = (recipient: string, patch: Partial<ImportedRule> = {}): ImportedRule => ({
  enabled: true,
  priorities: [],
  typeKeys: [],
  assigneeIds: [],
  boardId: "",
  recipients: [recipient],
  ...patch,
});

const catchAll = (recipient: string): ImportedRule => rule(recipient);

describe("routing import schema", () => {
  it("rejects malformed rules with JSON paths", () => {
    const { issues } = parseRoutingImport(
      `[{"recipients":["${id(1)}","bad"]},{"priorities":"high"},{"board_id":"nope","recipients":[]}]`,
    );
    const paths = issues.map((issue) => issue.path);
    expect(paths).toContain("[0].recipients[1]");
    expect(paths).toContain("[1].priorities");
    expect(paths).toContain("[2].board_id");
    expect(paths).toContain("[2].recipients");
  });

  it("matches the server's UUIDv4 validation exactly", () => {
    const upper = parseRoutingImport(`[{"recipients":["${id(1).toUpperCase()}"]}]`);
    expect(upper.issues.map((issue) => issue.path)).toContain("[0].recipients[0]");
    const v5 = parseRoutingImport(`[{"recipients":["a1000000-0000-5000-8000-000000000001"]}]`);
    expect(v5.issues.map((issue) => issue.path)).toContain("[0].recipients[0]");
  });

  it("surfaces unknown fields as non-blocking warnings", () => {
    const { issues } = parseRoutingImport(`[{"recipients":["${id(1)}"],"mystery":true}]`);
    expect(issues).toEqual([
      { path: "[0].mystery", message: "unknown field; it will be ignored", severity: "warning" },
    ]);
    expect(hasImportErrors(issues)).toBe(false);
  });

  it("rejects invalid JSON and non-array roots", () => {
    expect(parseRoutingImport("{").issues[0].path).toBe("$");
    expect(parseRoutingImport(`{"rules":[]}`).issues[0].path).toBe("$");
  });

  it("enforces the catch-all invariant on import", () => {
    const misplaced = parseRoutingImport(`[{"recipients":["${id(1)}"]},{"priorities":["high"],"recipients":["${id(2)}"]}]`);
    expect(misplaced.issues.some((issue) => issue.path === "[0]")).toBe(true);
    const two = parseRoutingImport(`[{"recipients":["${id(1)}"]},{"recipients":["${id(2)}"]}]`);
    expect(two.issues.some((issue) => issue.message.includes("only one"))).toBe(true);
  });

  it("round-trips an export through import", () => {
    const rules = [rule(id(1), { priorities: ["high"] }), catchAll(id(2))];
    const parsed = parseRoutingImport(exportRoutingRules(rules));
    expect(parsed.issues).toEqual([]);
    expect(parsed.rules).toEqual(rules);
  });
});

describe("routing import apply", () => {
  const current = [rule(id(1), { typeKeys: ["bug"] }), catchAll(id(9))];
  const imported = [rule(id(2), { priorities: ["high"] })];

  it("merge appends before the existing catch-all", () => {
    const result = applyRoutingImport(current, imported, "merge");
    expect(result.rolledBack).toBe(false);
    expect(result.rules.map((item) => item.recipients[0])).toEqual([id(1), id(2), id(9)]);
    expect(result.rules[result.rules.length - 1].recipients[0]).toBe(id(9));
  });

  it("replace swaps the list and counts every imported rule as added", () => {
    const result = applyRoutingImport(current, imported, "replace");
    expect(result.rolledBack).toBe(false);
    expect(result.rules).toEqual(imported);
    expect(result.added).toBe(imported.length);
  });

  it("rolls back when merge would create two catch-alls", () => {
    const result = applyRoutingImport(current, [catchAll(id(3))], "merge");
    expect(result.rolledBack).toBe(true);
    expect(result.rules).toEqual(current);
    expect(result.error).toMatch(/two enabled catch-all/);
  });

  it("rolls back an invalid final order", () => {
    const invalid = [catchAll(id(3)), rule(id(4), { priorities: ["high"] })];
    const result = applyRoutingImport(current, invalid, "replace");
    expect(result.rolledBack).toBe(true);
    expect(result.rules).toEqual(current);
    expect(result.error).toMatch(/catch-all rule must be the last/);
  });

  it("previews duplicate and unreachable conflicts", () => {
    const rules = [rule(id(1), { priorities: ["high"] }), rule(id(2), { priorities: ["high"] }), catchAll(id(3))];
    const conflicts = previewRoutingConflicts(rules);
    expect(conflicts.map((conflict) => conflict.code)).toContain("duplicate_rule");
  });
});
