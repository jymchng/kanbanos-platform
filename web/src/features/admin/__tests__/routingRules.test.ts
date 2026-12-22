import { describe, expect, it } from "vitest";
import {
  moveRule,
  moveRuleBy,
  parseRoutingRules,
  serializeRoutingRules,
  validateRoutingRules,
} from "../routingRules";

const rule = (recipients: string, extra = "") =>
  `{"priorities":["high"]${extra},"recipients":["${recipients}"]}`;

describe("routing rule model", () => {
  it("round-trips between the structured drafts and the raw JSON", () => {
    const raw = `[${rule("a1000000-0000-4000-8000-000000000001")},{"recipients":["a1000000-0000-4000-8000-000000000002"],"enabled":false}]`;
    const parsed = parseRoutingRules(raw);
    expect(parsed.error).toBeUndefined();
    expect(parsed.rules).toHaveLength(2);
    expect(parsed.rules[0]).toMatchObject({ priorities: "high", enabled: true });
    expect(parsed.rules[1].enabled).toBe(false);

    const reparsed = parseRoutingRules(serializeRoutingRules(parsed.rules));
    expect(reparsed.rules).toEqual(parsed.rules);
  });

  it("reports malformed JSON and non-array input", () => {
    expect(parseRoutingRules("not json").error).toMatch(/valid JSON/);
    expect(parseRoutingRules(`{"a":1}`).error).toMatch(/JSON array/);
    expect(parseRoutingRules(`[1]`).error).toMatch(/JSON object/);
  });

  it("validates recipients, board ids and catch-all placement", () => {
    const parsed = parseRoutingRules(
      `[{"recipients":[]},{"board_id":"nope","recipients":["bad"]},{"recipients":["a1000000-0000-4000-8000-000000000001"]}]`,
    );
    const errors = validateRoutingRules(parsed.rules);
    expect(errors.some((message) => message.includes("at least one recipient"))).toBe(true);
    expect(errors.some((message) => message.includes("not a UUID"))).toBe(true);
    expect(errors.some((message) => message.includes("catch-all rule must be the last"))).toBe(true);
  });

  it("moves rules for drag and keyboard and refuses to strand a catch-all", () => {
    const rules = parseRoutingRules(`[${rule("a")},${rule("b")},{"recipients":["c"]}]`).rules;
    const moved = moveRule(rules, 0, 1);
    expect(moved.error).toBeUndefined();
    expect(moved.rules.map((item) => item.recipients)).toEqual(["b", "a", "c"]);

    const blocked = moveRule(rules, 2, 0);
    expect(blocked.error).toMatch(/Catch-all rule must stay last/);
    expect(blocked.rules).toEqual(rules);

    expect(moveRuleBy(rules, 1, -1).rules.map((item) => item.recipients)).toEqual(["b", "a", "c"]);
  });
});
