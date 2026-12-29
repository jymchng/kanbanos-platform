import { expect, it } from "vitest";
import { freeKey, READY_MADE_RULES, readyMadeDraft, type Answers } from "../readyMadeRules";

const ANSWERS: Answers = {
  person: "PERSON", board: "BOARD", wip_board: "BOARD", days: "3", state: "ready", type: "bug", new_type: "task", title: "Weekly review",
  tag: "TAG", text: "Please check\nthe result",
};

// Run `npx vitest run readyMadeRules -u` after a change of the rules, and add a scenario for a new one
// to tests/integration/ready_made_rules_test.go, which sends these to a server.
it("sends the rules that the server test checks", async () => {
  const drafts = Object.fromEntries(READY_MADE_RULES.flatMap((rule) => {
    const draft = (answers: Answers) =>
      readyMadeDraft(rule, answers, { name: rule.name, key: `rule_${rule.id}`, zone: "Europe/Berlin", description: "" });
    const needed = Object.fromEntries(rule.asks.filter((ask) => !ask.optional).map(({ ask }) => [ask, ANSWERS[ask]]));
    return [
      [rule.id, draft(ANSWERS)],
      ...(rule.asks.some((ask) => ask.optional) ? [[`${rule.id}_anywhere`, draft(needed)]] : []),
    ];
  }));
  const text = `${JSON.stringify(drafts, null, 2)}\n`;
  expect(text).not.toContain("{{");
  await expect(text).toMatchFileSnapshot("../../../../../tests/integration/testdata/ready_made_rules.json");
});

it("offers six to ten rules", () => {
  expect(READY_MADE_RULES.length).toBeGreaterThanOrEqual(6);
  expect(READY_MADE_RULES.length).toBeLessThanOrEqual(10);
});

it("finds a key that no rule has, within the server's limit", () => {
  expect(freeKey("rule_a", [])).toBe("rule_a");
  expect(freeKey("rule_a", ["rule_a", "rule_a_2"])).toBe("rule_a_3");
  const long = "k".repeat(64);
  expect(freeKey(long, [long])).toBe(`${"k".repeat(62)}_2`);
});
