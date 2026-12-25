import type { AutomationDef } from "@/lib/api";

/** The execution policy fields that the rule form shows. */
const FORM_POLICY_KEYS = [
  "max_runs_per_hour", "alert_channels", "alert_after_failures", "alert_cooldown", "alert_recipients",
  "alert_digest", "alert_escalation_after", "alert_escalation_recipients", "alert_escalation_webhook",
  "quiet_hours", "alert_routing", "alert_fallback_recipients",
];

/**
 * The PUT body that saves the rule as the server sent it, with `changes` on
 * top. A PUT replaces the whole rule, so everything the page does not know
 * goes back unchanged, and the server refuses it if the rule changed since.
 */
export function ruleBody(def: AutomationDef, changes: Record<string, unknown> = {}): Record<string, unknown> {
  return {
    name: def.name,
    description: def.description ?? "",
    enabled: def.enabled,
    trigger: def.trigger,
    conditions: def.conditions ?? [],
    actions: def.actions ?? [],
    execution_policy: def.execution_policy ?? {},
    expected_version: def.version,
    ...changes,
  };
}

/** The form's policy plus the stored policy fields that the form does not show. */
export function mergePolicy(def: AutomationDef, form: Record<string, unknown>): Record<string, unknown> {
  const hidden = Object.entries(def.execution_policy ?? {}).filter(([key]) => !FORM_POLICY_KEYS.includes(key));
  return { ...Object.fromEntries(hidden), ...form };
}

const PARTS: [string, (def: AutomationDef) => unknown][] = [
  ["name", (d) => d.name],
  ["description", (d) => d.description ?? ""],
  ["enabled or disabled", (d) => d.enabled],
  ["trigger", (d) => d.trigger],
  ["conditions", (d) => d.conditions ?? []],
  ["actions", (d) => d.actions ?? []],
  ["policy and alerts", (d) => d.execution_policy ?? {}],
];

/** Names the parts in which two versions of a rule differ. */
export function changedParts(before: AutomationDef, after: AutomationDef): string[] {
  return PARTS.filter(([, read]) => JSON.stringify(read(before)) !== JSON.stringify(read(after))).map(([name]) => name);
}

/** Sorts the server's problems by the form field they concern. */
export function sortProblems(problems: string[]) {
  const sorted = { trigger: [] as string[], actions: new Map<number, string>(), other: [] as string[] };
  for (const problem of problems) {
    const action = /^actions\[(\d+)\]: (.*)$/s.exec(problem);
    if (action) sorted.actions.set(Number(action[1]), action[2]);
    else if (/^(trigger|task_stale) /.test(problem)) sorted.trigger.push(problem);
    else sorted.other.push(problem);
  }
  return sorted;
}
