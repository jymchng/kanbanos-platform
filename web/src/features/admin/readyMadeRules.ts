/**
 * Ready-made automation rules. The JSON holds their definitions with {{answers}}
 * to fill in. readyMadeRules.test.ts writes what is sent for them to
 * tests/integration/testdata/ready_made_rules.json, and ready_made_rules_test.go
 * checks that the server does with it what each sentence promises.
 */
import { api, type AutomationDef } from "@/lib/api";
import rules from "./readyMadeRules.json";

/** What a ready-made rule asks for. */
export type Ask = "person" | "board" | "wip_board" | "days" | "state" | "type" | "new_type" | "title" | "tag" | "text";
export type Answers = Partial<Record<Ask, string>>;

/** A rule that is not saved yet, as POST /automations takes it. */
export type RuleDraft = Pick<AutomationDef, "key" | "name" | "enabled" | "trigger" | "actions"> &
  Partial<Pick<AutomationDef, "description" | "workspace_id" | "conditions" | "execution_policy">>;

/** Saves a new rule and returns its id. */
export async function createRule(rule: unknown): Promise<string | undefined> {
  const saved = (await api.post("/automations", rule)) as { data?: { id?: string } } | null;
  return saved?.data?.id;
}

export interface ReadyMadeRule {
  id: string;
  name: string;
  sentence: string;
  asks: { ask: Ask; optional: boolean }[];
  trigger: unknown;
  conditions: unknown[];
  actions: unknown[];
}

export const READY_MADE_RULES: ReadyMadeRule[] = rules.map((rule) => ({
  ...rule,
  asks: rule.asks.map((ask) => ({ ask: ask.replace("?", "") as Ask, optional: ask.endsWith("?") })),
}));

/** Puts the answers in. A setting whose answer was left out is dropped. */
function fill(value: unknown, values: Record<string, string>): unknown {
  if (typeof value === "string") return value.replace(/\{\{(\w+)\}\}/g, (_, key: string) => values[key] ?? "");
  if (Array.isArray(value)) return value.map((item) => fill(item, values));
  if (value === null || typeof value !== "object") return value;
  return Object.fromEntries(Object.entries(value).map(([key, item]) => [key, fill(item, values)]).filter(([, item]) => item !== ""));
}

export function readyMadeDraft(
  rule: ReadyMadeRule,
  answers: Answers,
  settings: { name: string; key: string; zone: string; description: string },
): RuleDraft {
  const values = { ...answers, hours: String(Number(answers.days) * 24), zone: settings.zone };
  return {
    key: settings.key,
    name: settings.name,
    description: settings.description,
    enabled: true,
    trigger: fill(rule.trigger, values) as RuleDraft["trigger"],
    conditions: (fill(rule.conditions, values) as NonNullable<RuleDraft["conditions"]>).filter((condition) => "value" in condition),
    actions: fill(rule.actions, values) as RuleDraft["actions"],
  };
}

/** The rule in one sentence; `words` are the answers as people know them. */
export function describe(rule: ReadyMadeRule, words: Record<string, string>): string {
  return rule.sentence.replace(/\{(\w+)\}/g, (_, key: string) => words[key] ?? "…");
}

/** The first of key, key_2, key_3 … that no rule has. The server allows 64 characters. */
export function freeKey(wanted: string, taken: string[]): string {
  for (let n = 1; ; n += 1) {
    const suffix = n === 1 ? "" : `_${n}`;
    const key = wanted.slice(0, 64 - suffix.length) + suffix;
    if (!taken.includes(key)) return key;
  }
}
