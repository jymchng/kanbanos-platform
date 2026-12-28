/**
 * AutomationsPage — automation rules administration.
 *
 * Lists automation rules, toggles, edits (PUT /automations/{id} with the full
 * definition), deletes and creates them. One form creates and edits: a trigger
 * type select, a simple conditions builder (field/op/value rows), an actions
 * builder (type select + config JSON) and an execution policy. What the form
 * cannot show is sent back unchanged (see automationEdit.ts). Per-rule runs
 * are fetched from GET /automations/{id}/runs.
 *
 * Raw `api` calls: create/update automation — the typed createAutomation /
 * updateAutomation signatures are not part of the shared contract; the raw
 * client is used and responses pass through `unwrap()`. listAutomations and
 * listAutomationRuns use typed helpers.
 */
import { Fragment, useCallback, useEffect, useId, useRef, useState } from "react";
import { RoutingTransferPanel } from "./RoutingTransferPanel";
import { RoutingPinsPanel } from "./RoutingPinsPanel";
import { RoutingVersionsPanel } from "./RoutingVersionsPanel";
import { RoutingRulesPanel } from "./RoutingRulesPanel";
import { StaleDryRun } from "./StaleDryRun";
import { WIPDryRun } from "./WIPDryRun";
import { WIPLimitFields } from "./WIPLimitFields";
import { AssignFields } from "./AssignFields";
import { Link, useParams } from "react-router-dom";
import {
  analyzeAutomationRouting,
  api,
  ApiError,
  getAutomation,
  getAutomationAlertState,
  getAutomationCatalog,
  getSessionIdentity,
  getAutomationRun,
  getRoutingRuleSchema,
  listAutomationAlerts,
  listAutomationRuns,
  listAutomations,
  muteAutomationAlerts,
  replayAutomationRun,
  retryAutomationRun,
  sendTestAutomationAlert,
  simulateAutomationRouting,
  unmuteAutomationAlerts,
} from "@/lib/api";
import type {
  AutomationAlertHistory,
  AutomationAlertState,
  AutomationCatalog,
  AutomationDef,
  AutomationRun,
  RoutingSimulation,
  RoutingWarning,
} from "@/lib/api";
import { errText } from "@/lib/errors";
import {
  AutomationRunFilters,
  EMPTY_RUN_FILTERS,
  automationRunQuery,
  canReplay,
  canRetry,
  runLabel,
} from "./automationRuns";
import {
  ActionDiffRow,
  diffRunActions,
  EMPTY_TIMELINE_FILTER,
  filterTimeline,
  runTimeline,
  TimelineEvent,
  TimelineFilter,
  timelineActionTypes,
} from "./runDiff";
import { RoutingRuleEditor } from "./RoutingRuleEditor";
import { matrixTasks, shortRecipients, splitList, type SimulatedTask } from "./routingSimulator";
import { CreateTaskFields } from "./CreateTaskFields";
import { CopyRuleDialog, NewRuleDialog } from "./RuleStartDialogs";
import { createRule, type RuleDraft } from "./readyMadeRules";
import { defaultSchedule, NextRuns, ScheduleFields } from "./ScheduleFields";
import { RoutingCard } from "./RoutingCard";
import { changedParts, mergePolicy, ruleBody, sortProblems } from "./automationEdit";
import { NamedIdsField } from "./access/NamedIdsField";
import { NeedsPermission, useMayAdminister } from "./tenantPermission";
import {
  applyRoutingImport,
  type ApplyResult,
  exportRoutingRules,
  type ImportMode,
  hasImportErrors,
  parseRoutingImport,
  type ValidationIssue,
} from "./routingImportExport";
import {
  Badge,
  Button,
  Card,
  Dialog,
  EmptyState,
  Input,
  Select,
  Spinner,
  Textarea,
} from "@/components/ui";
import { formatDateTime, formatNumber } from "@/lib/format";

// ---------------------------------------------------------------- helpers

const CONDITION_TYPES = ["field", "tag_present", "assignee_is", "state_in"] as const;

const CONDITION_OPS = [
  "equals", "not_equals", "greater_than", "less_than", "contains", "empty", "not_empty", "in",
] as const;

interface ConditionRow {
  type: string;
  field: string;
  op: string;
  value: string;
}

interface ActionRow {
  type: string;
  config: string;
}

interface AutomationLocal {
  /** The rule as the server sent it. */
  def: AutomationDef;
  id: string;
  key: string;
  name: string;
  description: string;
  enabled: boolean;
  workspace_id: string | null;
  trigger_type: string;
  trigger_config: string; // pretty JSON or ""
  conditions: ConditionRow[];
  actions: ActionRow[];
  max_runs_per_hour: number | null;
  alert_channels: string[];
  alert_after_failures: number | null;
  alert_cooldown: string;
  alert_recipients: string;
  alert_digest: string;
  alert_escalation_after: number | null;
  alert_escalation_recipients: string;
  alert_escalation_webhook: boolean;
  alert_routing: string; // pretty JSON
  alert_fallback_recipients: string;
  quiet_start: string;
  quiet_end: string;
  quiet_timezone: string;
  problems: string[];
  created_at?: string;
}

/** Normalize a raw client response (payload or {data, meta} envelope). */
function unwrap<T>(res: unknown): T {
  if (
    res !== null &&
    typeof res === "object" &&
    !Array.isArray(res) &&
    "data" in (res as Record<string, unknown>)
  ) {
    return (res as { data: T }).data;
  }
  return res as T;
}

function jsonOrEmpty(v: unknown): string {
  if (v === null || v === undefined || v === "") return "";
  if (typeof v === "string") return v;
  try {
    return JSON.stringify(v, null, 2);
  } catch {
    return String(v);
  }
}

/** Form text for a condition value; saving parses it, so "123" keeps its quotes. */
function conditionValue(v: unknown): string {
  if (typeof v !== "string") return jsonOrEmpty(v);
  try {
    JSON.parse(v);
    return JSON.stringify(v);
  } catch {
    return v;
  }
}

function isStale(e: unknown): boolean {
  return e instanceof ApiError && e.code === "concurrency_conflict";
}

const CHANGED = "Someone else changed this rule after you opened it.";

/** Says that the rule changed, in which parts, and what that means here. */
function changedByOthers(before: AutomationDef, after: AutomationDef, result: string): string {
  const parts = changedParts(before, after);
  return (parts.length > 0 ? CHANGED.replace(/\.$/, ` (${parts.join(", ")}).`) : CHANGED) + ` ${result}`;
}

const idList = (value: string) => value.split(",").map((id) => id.trim()).filter(Boolean);

function asAutomation(v: unknown): AutomationLocal | null {
  const a = (v ?? {}) as Record<string, unknown>;
  if (!a.id) return null;
  const trigger = (a.trigger ?? {}) as Record<string, unknown>;
  const policy = (a.execution_policy ?? {}) as Record<string, unknown>;
  const conds = Array.isArray(a.conditions) ? a.conditions : [];
  const acts = Array.isArray(a.actions) ? a.actions : [];
  return {
    def: v as AutomationDef,
    id: String(a.id),
    key: String(a.key ?? ""),
    name: String(a.name ?? ""),
    description: String(a.description ?? ""),
    enabled: !!a.enabled,
    workspace_id: a.workspace_id ? String(a.workspace_id) : null,
    trigger_type: String(trigger.type ?? ""),
    trigger_config: jsonOrEmpty(trigger.config),
    conditions: conds.map((raw) => {
      const c = (raw ?? {}) as Record<string, unknown>;
      return {
        type: String(c.type ?? "field"),
        field: String(c.field ?? ""),
        op: String(c.op ?? "equals"),
        value: conditionValue(c.value),
      };
    }),
    actions: acts.map((raw) => {
      const c = (raw ?? {}) as Record<string, unknown>;
      return { type: String(c.type ?? ""), config: jsonOrEmpty(c.config) };
    }),
    max_runs_per_hour: typeof policy.max_runs_per_hour === "number" ? policy.max_runs_per_hour : null,
    alert_channels: Array.isArray(policy.alert_channels)
      ? policy.alert_channels.filter((channel): channel is string => typeof channel === "string")
      : [],
    alert_after_failures: typeof policy.alert_after_failures === "number" ? policy.alert_after_failures : null,
    alert_cooldown: typeof policy.alert_cooldown === "string" ? policy.alert_cooldown : "",
    alert_recipients: Array.isArray(policy.alert_recipients)
      ? policy.alert_recipients.filter((id): id is string => typeof id === "string").join(", ")
      : "",
    alert_digest: typeof policy.alert_digest === "string" ? policy.alert_digest : "",
    alert_escalation_after:
      typeof policy.alert_escalation_after === "number" ? policy.alert_escalation_after : null,
    alert_escalation_recipients: Array.isArray(policy.alert_escalation_recipients)
      ? policy.alert_escalation_recipients.filter((id): id is string => typeof id === "string").join(", ")
      : "",
    alert_escalation_webhook: policy.alert_escalation_webhook === true,
    alert_routing: jsonOrEmpty(policy.alert_routing),
    alert_fallback_recipients: Array.isArray(policy.alert_fallback_recipients)
      ? policy.alert_fallback_recipients.filter((id): id is string => typeof id === "string").join(", ")
      : "",
    quiet_start: typeof (policy.quiet_hours as Record<string, unknown> | undefined)?.start === "string"
      ? String((policy.quiet_hours as Record<string, unknown>).start) : "",
    quiet_end: typeof (policy.quiet_hours as Record<string, unknown> | undefined)?.end === "string"
      ? String((policy.quiet_hours as Record<string, unknown>).end) : "",
    quiet_timezone: typeof (policy.quiet_hours as Record<string, unknown> | undefined)?.timezone === "string"
      ? String((policy.quiet_hours as Record<string, unknown>).timezone) : "",
    problems: Array.isArray(a.problems) ? a.problems.map(String) : [],
    created_at: a.created_at ? String(a.created_at) : undefined,
  };
}

function toAutomationLocal(def: AutomationDef): AutomationLocal {
  return asAutomation(def as unknown) ?? {
    def,
    id: String((def as unknown as Record<string, unknown>).id ?? ""),
    key: "",
    name: "",
    description: "",
    enabled: false,
    workspace_id: null,
    trigger_type: "",
    trigger_config: "",
    conditions: [],
    actions: [],
    max_runs_per_hour: null,
    alert_channels: [],
    alert_after_failures: null,
    alert_cooldown: "",
    alert_recipients: "",
    alert_digest: "",
    alert_escalation_after: null,
    alert_escalation_recipients: "",
    alert_escalation_webhook: false,
    alert_routing: "",
    alert_fallback_recipients: "",
    quiet_start: "",
    quiet_end: "",
    quiet_timezone: "",
    problems: [],
  };
}

function Banner({ kind, text, id }: { kind: "error" | "notice"; text: string; id?: string }) {
  return (
    <div
      id={id}
      role={kind === "error" ? "alert" : "status"}
      className={
        "mb-3 rounded border px-3 py-2 text-sm " +
        (kind === "error"
          ? "border-red-800 bg-red-950/60 text-red-200"
          : "border-emerald-800 bg-emerald-950/60 text-emerald-200")
      }
    >
      {text}
    </div>
  );
}

/** Why the stored rule cannot run, next to the field it concerns. */
function Problem(props: { text: string; id?: string }) {
  return <p id={props.id} className="mt-1 w-full break-words text-xs text-amber-300">{props.text}</p>;
}

function Field(props: { label: string; children: React.ReactNode; hint?: string }) {
  return (
    <label className="block text-sm">
      <span className="mb-1 block text-slate-300">{props.label}</span>
      {props.children}
      {props.hint ? <span className="mt-1 block text-xs text-slate-500">{props.hint}</span> : null}
    </label>
  );
}

// ---------------------------------------------------------------- page

export default function AutomationsPage() {
  const [automations, setAutomations] = useState<AutomationLocal[]>([]);
  const [selectedId, setSelectedId] = useState<string | null>(null);
  const [loading, setLoading] = useState(true);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [notice, setNotice] = useState<string | null>(null);
  const [showCreate, setShowCreate] = useState(false);
  const [copying, setCopying] = useState<AutomationLocal | null>(null);
  // The ordinary form for a new rule: filled with a draft, or empty.
  const [form, setForm] = useState<{ draft: RuleDraft | null } | null>(null);
  const [editingId, setEditingId] = useState<string | null>(null);
  const [deleting, setDeleting] = useState<AutomationLocal | null>(null);
  const canConfigure = useMayAdminister("configure", "automation");
  const editButton = useRef<HTMLButtonElement>(null);
  const newButton = useRef<HTMLButtonElement>(null);
  const rulesHeading = useRef<HTMLHeadingElement>(null);
  const [runsFor, setRunsFor] = useState<string | null>(null);
  const [alertsFor, setAlertsFor] = useState<string | null>(null);
  const [simulatorFor, setSimulatorFor] = useState<string | null>(null);
  const [routingFor, setRoutingFor] = useState<string | null>(null);

  const selected = automations.find((a) => a.id === selectedId) ?? null;

  const loadList = useCallback(async () => {
    setLoading(true);
    setError(null);
    try {
      const list = unwrap<AutomationDef[]>((await listAutomations()) as unknown) ?? [];
      const mapped = list.map(toAutomationLocal);
      setAutomations(mapped);
      setSelectedId((cur) => (cur && mapped.some((a) => a.id === cur) ? cur : mapped[0]?.id ?? null));
    } catch (e) {
      setError(errText(e));
    } finally {
      setLoading(false);
    }
  }, []);

  useEffect(() => {
    void loadList();
  }, [loadList]);

  const takenKeys = automations.map((a) => a.key);
  const openForm = (draft: RuleDraft | null) => {
    setShowCreate(false);
    setCopying(null);
    setForm({ draft });
  };
  // The first step, which had the focus before, is gone by now.
  const closeNew = () => {
    setShowCreate(false);
    setCopying(null);
    setForm(null);
    window.setTimeout(() => newButton.current?.focus(), 0);
  };
  const created = async (msg: string, id?: string) => {
    closeNew();
    setNotice(msg);
    if (id) setSelectedId(id);
    await loadList();
  };

  const toggleEnabled = async (a: AutomationLocal) => {
    setBusy(true);
    setError(null);
    try {
      await api.put(`/automations/${a.id}`, ruleBody(a.def, { enabled: !a.enabled }));
      setNotice(`Rule "${a.name}" ${a.enabled ? "disabled" : "enabled"}.`);
      await loadList();
    } catch (e) {
      if (isStale(e)) {
        await loadList();
        setNotice(null);
        setError(`Someone else changed "${a.name}", so nothing was saved. The rule below is now up to date: check it and try again.`);
      } else {
        setError(errText(e));
      }
    } finally {
      setBusy(false);
    }
  };

  return (
    <div className="space-y-4 px-4 py-6 md:px-6">
      <div className="flex flex-wrap items-center gap-3 border-b border-slate-800 pb-2">
        <h1 className="text-sm font-bold uppercase tracking-[0.12em] text-slate-200">Automations</h1>
        <div className="ml-auto flex gap-2">
          {canConfigure ? (
            <Button ref={newButton} variant="secondary" onClick={() => setShowCreate(true)}>New rule</Button>
          ) : null}
          <Button variant="ghost" onClick={() => void loadList()}>Reload</Button>
        </div>
      </div>

      {canConfigure ? null : <NeedsPermission action="Changing or testing rules" permission="configure" />}
      {error ? <Banner kind="error" text={error} /> : null}
      {notice ? <Banner kind="notice" text={notice} /> : null}

      <div className="grid grid-cols-1 gap-4 lg:grid-cols-[minmax(280px,1fr)_3fr]">
        <Card className="min-w-0 p-3">
          <h2 ref={rulesHeading} tabIndex={-1} className="mb-2 text-xs font-semibold uppercase tracking-wide text-slate-400 focus:outline-none">
            Rules ({formatNumber(automations.length)})
          </h2>
          {loading ? (
            <div className="flex items-center gap-2 p-2 text-sm text-slate-400">
              <Spinner label="" /> Loading...
            </div>
          ) : automations.length === 0 ? (
            <EmptyState title="No automation rules" description="Create the first automation rule." />
          ) : (
            <ul className="space-y-1">
              {automations.map((a) => (
                <li key={a.id}>
                  <button
                    type="button"
                    onClick={() => setSelectedId(a.id)}
                    className={
                      "w-full rounded px-2 py-1.5 text-left " +
                      (a.id === selectedId ? "bg-indigo-950/70 ring-1 ring-indigo-800" : "hover:bg-slate-900")
                    }
                  >
                    <div className="flex items-center gap-2">
                      <span className="mr-auto truncate text-sm text-slate-200">{a.name}</span>
                      {a.problems.length > 0 ? (
                        <Badge className="shrink-0 border-amber-700 text-amber-300">cannot run</Badge>
                      ) : null}
                      <Badge
                        className={
                          "shrink-0 " +
                          (a.enabled ? "border-emerald-700 text-emerald-300" : "text-slate-400")
                        }
                      >
                        {a.enabled ? "enabled" : "disabled"}
                      </Badge>
                    </div>
                    <div className="mt-0.5 flex items-center gap-2 text-xs text-slate-500">
                      <span className="font-mono">{a.key}</span>
                      <span className="ml-auto truncate">{a.trigger_type}</span>
                    </div>
                  </button>
                </li>
              ))}
            </ul>
          )}
        </Card>

        <div className="min-w-0 space-y-4">
          {selected ? (
            <Card className="p-4">
              <div className="mb-3 flex flex-wrap items-center gap-2">
                <h2 className="text-base font-semibold text-slate-100">{selected.name}</h2>
                <Badge className="font-mono">{selected.key}</Badge>
                <Badge>{selected.trigger_type}</Badge>
                <span className="ml-auto flex flex-wrap justify-end gap-2">
                  {canConfigure ? (
                    <>
                      <Button ref={editButton} size="sm" variant="secondary" onClick={() => setEditingId(selected.id)}>Edit</Button>
                      <Button size="sm" variant="secondary" disabled={loading} onClick={() => setCopying(selected)}>Copy</Button>
                      <Button size="sm" variant="danger" onClick={() => setDeleting(selected)}>Delete</Button>
                      <Button size="sm" variant={selected.enabled ? "danger" : "secondary"} onClick={() => void toggleEnabled(selected)} disabled={busy}>
                        {selected.enabled ? "Disable" : "Enable"}
                      </Button>
                    </>
                  ) : null}
                  <Button size="sm" variant="secondary" onClick={() => setRunsFor(runsFor === selected.id ? null : selected.id)}>
                    {runsFor === selected.id ? "Hide runs" : "View runs"}
                  </Button>
                  <Button size="sm" variant="secondary" onClick={() => setAlertsFor(alertsFor === selected.id ? null : selected.id)}>
                    {alertsFor === selected.id ? "Hide alerts" : "View alerts"}
                  </Button>
                  {canConfigure ? (
                    <Button size="sm" variant="secondary" onClick={() => setSimulatorFor(simulatorFor === selected.id ? null : selected.id)}>
                      {simulatorFor === selected.id ? "Hide simulator" : "Routing simulator"}
                    </Button>
                  ) : null}
                  <Button size="sm" variant="secondary" onClick={() => setRoutingFor(routingFor === selected.id ? null : selected.id)}>
                    {routingFor === selected.id ? "Hide routing" : "View routing"}
                  </Button>
                </span>
              </div>
              {selected.problems.length > 0 ? (
                <div className="mb-3 rounded border border-amber-700 bg-amber-950/40 px-3 py-2 text-sm text-amber-200">
                  <p className="font-semibold">This rule cannot run as configured</p>
                  <ul className="mt-1 list-disc pl-5">
                    {selected.problems.map((problem) => <li key={problem} className="break-words">{problem}</li>)}
                  </ul>
                  {canConfigure ? (
                    <Button size="sm" variant="secondary" className="mt-2" onClick={() => setEditingId(selected.id)}>
                      Fix this rule
                    </Button>
                  ) : null}
                </div>
              ) : null}
              {selected.description ? (
                <p className="mb-3 text-sm text-slate-400">{selected.description}</p>
              ) : null}

              <div className="grid grid-cols-1 gap-3 md:grid-cols-2">
                <div className="rounded border border-slate-800 bg-slate-900/50 p-3">
                  <h3 className="mb-1 text-xs font-semibold uppercase tracking-wide text-slate-400">Trigger</h3>
                  <p className="font-mono text-sm text-indigo-300">{selected.trigger_type}</p>
                  {selected.trigger_config ? (
                    <pre className="mt-1 max-h-32 overflow-auto rounded bg-slate-950 p-2 text-xs text-slate-400">
                      {selected.trigger_config}
                    </pre>
                  ) : null}
                  {selected.trigger_type === "scheduled" && selected.enabled ? (
                    <NextRuns config={selected.trigger_config} />
                  ) : null}
                </div>
                <div className="rounded border border-slate-800 bg-slate-900/50 p-3">
                  <h3 className="mb-1 text-xs font-semibold uppercase tracking-wide text-slate-400">Policy</h3>
                  <p className="text-sm text-slate-300">
                    Max runs per hour: {formatNumber(selected.max_runs_per_hour, "unlimited")}
                  </p>
                  <p className="text-sm text-slate-300">
                    Alerts: {selected.alert_channels.length > 0 ? selected.alert_channels.join(", ") : "disabled"}
                    {selected.alert_after_failures ? ` after ${formatNumber(selected.alert_after_failures)} failure(s)` : ""}
                    {selected.alert_cooldown ? ` · cooldown ${selected.alert_cooldown}` : ""}
                    {selected.alert_digest ? ` · digest ${selected.alert_digest}` : ""}
                    {selected.alert_escalation_after ? ` · escalate after ${formatNumber(selected.alert_escalation_after)}` : ""}
                    {selected.quiet_start && selected.quiet_end
                      ? ` · quiet ${selected.quiet_start}-${selected.quiet_end}`
                      : ""}
                  </p>
                  {selected.created_at ? (
                    <p className="mt-1 text-xs text-slate-500">
                      Created {formatDateTime(selected.created_at)}
                    </p>
                  ) : null}
                </div>
              </div>

              <h3 className="mt-3 mb-1 text-xs font-semibold uppercase tracking-wide text-slate-400">
                Conditions
              </h3>
              {selected.conditions.length === 0 ? (
                <p className="text-sm text-slate-500">No conditions (rule fires on every matching trigger event).</p>
              ) : (
                <div className="overflow-x-auto">
                <table className="w-full text-sm">
                  <thead>
                    <tr className="border-b border-slate-800 text-left text-xs uppercase tracking-wide text-slate-500">
                      <th className="py-1 pr-3 font-medium">Type</th>
                      <th className="py-1 pr-3 font-medium">Field</th>
                      <th className="py-1 pr-3 font-medium">Op</th>
                      <th className="py-1 font-medium">Value</th>
                    </tr>
                  </thead>
                  <tbody>
                    {selected.conditions.map((c, i) => (
                      <tr key={i} className="border-b border-slate-900">
                        <td className="py-1 pr-3 text-slate-300">{c.type}</td>
                        <td className="py-1 pr-3 font-mono text-xs text-slate-400">{c.field || "-"}</td>
                        <td className="py-1 pr-3 text-slate-300">{c.op || "-"}</td>
                        <td className="py-1 font-mono text-xs text-slate-400">{c.value || "-"}</td>
                      </tr>
                    ))}
                  </tbody>
                </table>
                </div>
              )}

              <h3 className="mt-3 mb-1 text-xs font-semibold uppercase tracking-wide text-slate-400">Actions</h3>
              {selected.actions.length === 0 ? (
                <p className="text-sm text-slate-500">No actions configured.</p>
              ) : (
                <ul className="space-y-1">
                  {selected.actions.map((a, i) => (
                    <li key={i} className="rounded border border-slate-800 bg-slate-900/50 p-2 text-sm">
                      <span className="font-mono text-indigo-300">{a.type}</span>
                      {a.config ? (
                        <pre className="mt-1 max-h-24 overflow-auto rounded bg-slate-950 p-2 text-xs text-slate-400">
                          {a.config}
                        </pre>
                      ) : null}
                    </li>
                  ))}
                </ul>
              )}
            </Card>
          ) : (
            <Card className="p-6">
              <EmptyState title="No rule selected" description="Select an automation rule on the left." />
            </Card>
          )}

          {canConfigure && selected?.trigger_type === "task_stale" ? <StaleDryRun key={selected.id} automationId={selected.id} /> : null}
          {canConfigure && selected?.trigger_type === "wip_limit_exceeded" ? <WIPDryRun key={selected.id} automationId={selected.id} /> : null}
          {runsFor && selected ? <RunsCard key={runsFor} canConfigure={canConfigure} automationId={runsFor} name={selected.name} /> : null}
          {alertsFor && selected ? (
            <AlertsCard
              key={alertsFor}
              canConfigure={canConfigure}
              automationId={alertsFor}
              name={selected.name}
              channels={selected.alert_channels}
            />
          ) : null}
          {simulatorFor && selected && simulatorFor === selected.id ? (
            <RoutingSimulatorCard
              key={simulatorFor}
              automationId={simulatorFor}
              name={selected.name}
            />
          ) : null}
          {routingFor && selected && routingFor === selected.id ? (
            <RoutingCard
              key={routingFor}
              canConfigure={canConfigure}
              automationId={routingFor}
              name={selected.name}
              initialRouting={selected.alert_routing}
              initialFallback={selected.alert_fallback_recipients}
              onSave={async (routing, fallback) => {
                try {
                  await api.put(`/automations/${routingFor}`, ruleBody(selected.def, {
                    execution_policy: {
                      ...selected.def.execution_policy,
                      alert_routing: JSON.parse(routing),
                      alert_fallback_recipients: idList(fallback),
                    },
                  }));
                } catch (e) {
                  if (!isStale(e)) throw e;
                  throw new Error("Someone else changed this rule, so nothing was saved. Your text is kept: check the routing audit below, then press Reload at the top of the page and save again.");
                }
                await loadList();
              }}
            />
          ) : null}
        </div>
      </div>

      {showCreate ? (
        <NewRuleDialog takenKeys={takenKeys} onClose={closeNew} onSaved={created} onForm={openForm} />
      ) : null}
      {copying ? (
        <CopyRuleDialog rule={copying.def} takenKeys={takenKeys} onClose={() => setCopying(null)} onSaved={created} onForm={openForm} />
      ) : null}
      {form ? (
        <CreateAutomationDialog draft={form.draft ?? undefined} onClose={closeNew} onCreated={created} />
      ) : null}
      {editingId ? (
        <EditAutomationDialog
          automationId={editingId}
          onClose={() => setEditingId(null)}
          onSaved={async (msg) => {
            setEditingId(null);
            setNotice(msg);
            await loadList();
            // "Fix this rule" is gone once the rule is fixed.
            editButton.current?.focus();
          }}
        />
      ) : null}
      {deleting ? (
        <DeleteAutomationDialog
          rule={deleting}
          onClose={() => setDeleting(null)}
          onDeleted={async () => {
            setDeleting(null);
            setNotice(`Rule "${deleting.name}" deleted.`);
            await loadList();
            // The Delete button now belongs to another rule.
            rulesHeading.current?.focus();
          }}
        />
      ) : null}
    </div>
  );
}

function DeleteAutomationDialog(props: {
  rule: AutomationLocal;
  onClose: () => void;
  onDeleted: () => void | Promise<void>;
}) {
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);
  // What the person is about to delete: the rule on the page, or someone
  // else's newer version once this dialog has shown it.
  const [def, setDef] = useState(props.rule.def);
  const confirm = async () => {
    setBusy(true);
    setError(null);
    try {
      await api.del(`/automations/${def.id}?expected_version=${def.version ?? 0}`);
    } catch (e) {
      if (isStale(e)) {
        try {
          const current = await getAutomation(def.id);
          setError(changedByOthers(def, current, "Nothing was deleted. Check it below, then delete it or cancel."));
          setDef(current);
        } catch (loadError) {
          setError(`${CHANGED} Nothing was deleted. Their version could not be loaded: ${errText(loadError)}`);
        }
      } else {
        setError(errText(e));
      }
      setBusy(false);
      return;
    }
    await props.onDeleted();
  };
  return (
    <Dialog open onClose={props.onClose} title="Delete automation rule">
      {error ? <Banner kind="error" text={error} /> : null}
      <p className="break-words text-sm text-slate-300">
        Delete <strong className="text-slate-100">{def.name}</strong> (<span className="font-mono">{def.key}</span>)?
        Its run history, alert history and routing audit are deleted with it. This cannot be undone.
      </p>
      {def.enabled ? (
        <p className="mt-2 text-sm text-slate-400">To stop the rule and keep its history, disable it instead.</p>
      ) : null}
      <div className="mt-4 flex justify-end gap-2">
        <Button variant="secondary" onClick={props.onClose}>Cancel</Button>
        <Button variant="destructive" disabled={busy} onClick={() => void confirm()}>
          {busy ? "Deleting…" : "Delete rule"}
        </Button>
      </div>
    </Dialog>
  );
}

// ---------------------------------------------------------------- runs

function RunsCard(props: { canConfigure: boolean; automationId: string; name: string }) {
  const { workspaceId = "" } = useParams();
  const [runs, setRuns] = useState<AutomationRun[]>([]);
  const [total, setTotal] = useState(0);
  const [page, setPage] = useState(0);
  const [draft, setDraft] = useState<AutomationRunFilters>(EMPTY_RUN_FILTERS);
  const [filters, setFilters] = useState<AutomationRunFilters>(EMPTY_RUN_FILTERS);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState<string | null>(null);
  const pageSize = 10;

  const load = useCallback(async () => {
    setLoading(true);
    setError(null);
    try {
      const result = await listAutomationRuns(props.automationId, automationRunQuery(filters, page, pageSize));
      setRuns(result.items);
      setTotal(result.total);
    } catch (e) {
      setError(errText(e));
    } finally {
      setLoading(false);
    }
  }, [props.automationId, filters, page]);

  useEffect(() => {
    void load();
  }, [load]);

  const [busyRunId, setBusyRunId] = useState<string | null>(null);
  const [replayPreview, setReplayPreview] = useState<{ runId: string; actions: number } | null>(null);
  const [notice, setNotice] = useState<string | null>(null);
  const [diff, setDiff] = useState<{ origin: AutomationRun; child: AutomationRun } | null>(null);
  const [diffBusy, setDiffBusy] = useState<string | null>(null);
  const [timelineFilter, setTimelineFilter] = useState<TimelineFilter>(EMPTY_TIMELINE_FILTER);

  const openDiff = async (run: AutomationRun) => {
    if (!run.origin_run_id || diffBusy) return;
    setDiffBusy(run.id);
    setError(null);
    try {
      const origin = await getAutomationRun(props.automationId, run.origin_run_id);
      setTimelineFilter(EMPTY_TIMELINE_FILTER);
      setDiff({ origin, child: run });
    } catch (e) {
      setError(errText(e));
    } finally {
      setDiffBusy(null);
    }
  };

  // The busy guard is the double-click protection; the server also rejects a
  // second in-flight child run with a 409.
  const retryRun = async (run: AutomationRun) => {
    if (busyRunId) return;
    setBusyRunId(run.id);
    setNotice(null);
    try {
      await retryAutomationRun(props.automationId, run.id);
      setNotice("Retried the failed actions.");
      await load();
    } catch (e) {
      setError(errText(e));
    } finally {
      setBusyRunId(null);
    }
  };

  const previewReplay = async (run: AutomationRun) => {
    if (busyRunId) return;
    setBusyRunId(run.id);
    setNotice(null);
    try {
      const preview = await replayAutomationRun(props.automationId, run.id, true);
      setReplayPreview({ runId: run.id, actions: preview.action_results?.length ?? 0 });
      setNotice("Replay preview recorded. Confirm to execute it.");
      await load();
    } catch (e) {
      setError(errText(e));
    } finally {
      setBusyRunId(null);
    }
  };

  const confirmReplay = async () => {
    if (busyRunId || !replayPreview) return;
    setBusyRunId(replayPreview.runId);
    setNotice(null);
    try {
      await replayAutomationRun(props.automationId, replayPreview.runId, false);
      setReplayPreview(null);
      setNotice("Replay executed.");
      await load();
    } catch (e) {
      setError(errText(e));
    } finally {
      setBusyRunId(null);
    }
  };

  const statusColor = (s: string): string => {
    switch (s) {
      case "completed": return "border-emerald-700 text-emerald-300";
      case "failed": return "border-red-800 text-red-300";
      case "running": return "border-indigo-700 text-indigo-300";
      case "dry_run": return "border-amber-700 text-amber-300";
      default: return "";
    }
  };

  const shortTime = (value?: string | null) =>
    formatDateTime(value) || "-";

  return (
    <Card className="p-4">
      <div className="mb-2 flex items-center gap-2">
        <h2 className="text-sm font-semibold text-slate-100">Run history: {props.name}</h2>
        <Button size="sm" variant="ghost" className="ml-auto" onClick={() => void load()}>Refresh</Button>
      </div>

      <form
        className="mb-3 flex flex-wrap items-end gap-2"
        onSubmit={(event) => {
          event.preventDefault();
          setPage(0);
          setFilters(draft);
        }}
      >
        <Field label="Status">
          <Select
            aria-label="Filter runs by status"
            value={draft.status}
            onChange={(event) => setDraft({ ...draft, status: event.target.value })}
          >
            <option value="">Any status</option>
            <option value="completed">Completed</option>
            <option value="failed">Failed</option>
            <option value="dry_run">Dry run</option>
            <option value="running">Running</option>
            <option value="skipped">Skipped</option>
          </Select>
        </Field>
        <Field label="Trigger">
          <Input
            aria-label="Filter runs by trigger"
            placeholder="task_stale, task.assigned..."
            value={draft.trigger}
            onChange={(event) => setDraft({ ...draft, trigger: event.target.value })}
          />
        </Field>
        <Field label="Task id">
          <Input
            aria-label="Filter runs by task id"
            placeholder="UUID"
            value={draft.taskId}
            onChange={(event) => setDraft({ ...draft, taskId: event.target.value })}
          />
        </Field>
        <Field label="Kind">
          <Select
            aria-label="Filter dry runs"
            value={draft.dryRun}
            onChange={(event) => setDraft({ ...draft, dryRun: event.target.value })}
          >
            <option value="">Runs and dry runs</option>
            <option value="false">Runs only</option>
            <option value="true">Dry runs only</option>
          </Select>
        </Field>
        <Button size="sm" type="submit">Apply</Button>
        <Button
          size="sm"
          type="button"
          variant="ghost"
          onClick={() => {
            setDraft(EMPTY_RUN_FILTERS);
            setFilters(EMPTY_RUN_FILTERS);
            setPage(0);
          }}
        >
          Clear
        </Button>
      </form>

      {error ? <Banner kind="error" text={error} /> : null}
      {notice ? <Banner kind="notice" text={notice} /> : null}
      {loading ? (
        <div className="flex items-center gap-2 p-2 text-sm text-slate-400">
          <Spinner label="" /> Loading runs...
        </div>
      ) : runs.length === 0 ? (
        <p className="text-sm text-slate-500">No runs match these filters.</p>
      ) : (
        <table className="w-full text-sm">
          <thead>
            <tr className="border-b border-slate-800 text-left text-xs uppercase tracking-wide text-slate-500">
              <th className="py-1 pr-3 font-medium">Started</th>
              <th className="py-1 pr-3 font-medium">Trigger</th>
              <th className="py-1 pr-3 font-medium">Task</th>
              <th className="py-1 pr-3 font-medium">Status</th>
              <th className="py-1 pr-3 font-medium">Outcomes</th>
              <th className="py-1 pr-3 font-medium">Retry / replay</th>
              <th className="py-1 font-medium">Finished / error</th>
            </tr>
          </thead>
          <tbody>
            {runs.map((r) => {
              const attempted = r.action_results?.length ?? r.actions_run ?? 0;
              return (
                <Fragment key={r.id}>
                <tr className="border-b border-slate-900 align-top">
                  <td className="py-1.5 pr-3 text-xs text-slate-500">{shortTime(r.started_at)}</td>
                  <td className="py-1.5 pr-3 font-mono text-xs text-slate-300">
                    <div>{r.trigger_type || r.trigger_event || "-"}</div>
                    {r.trigger_type && r.trigger_event ? (
                      <div className="text-[10px] text-slate-600">{r.trigger_event}</div>
                    ) : null}
                  </td>
                  <td className="py-1.5 pr-3 text-xs">
                    {r.task_id ? (
                      <Link
                        className="text-indigo-300 underline decoration-indigo-800 hover:text-indigo-200"
                        to={`/workspaces/${workspaceId}/tasks?task=${r.task_id}`}
                        title={r.task_id}
                      >
                        Open card
                      </Link>
                    ) : (
                      <span className="text-slate-600">-</span>
                    )}
                  </td>
                  <td className="py-1.5 pr-3">
                    <Badge className={statusColor(r.dry_run ? "dry_run" : r.status)}>{runLabel(r)}</Badge>
                    {r.kind && r.kind !== "run" ? <Badge className="ml-1 border-slate-700 text-slate-400">{r.kind}</Badge> : null}
                    {r.dry_run ? <span className="ml-1 text-[10px] uppercase text-amber-400/80">no actions sent</span> : null}
                    {r.origin_run_id ? (
                      <div className="text-[10px] text-slate-600" title={r.origin_run_id}>
                        from {r.origin_run_id.slice(0, 8)}
                      </div>
                    ) : null}
                  </td>
                  <td className="py-1.5 pr-3 text-slate-300">
                    {formatNumber(r.actions_run ?? 0)}/{formatNumber(attempted)}
                    {r.action_results && r.action_results.length > 0 ? (
                      <details className="mt-1">
                        <summary className="cursor-pointer text-[10px] uppercase tracking-wide text-slate-500">
                          outcomes
                        </summary>
                        <ul className="mt-1 space-y-0.5">
                          {r.action_results.map((a, index) => (
                            <li key={`${r.id}-${index}`} className="font-mono text-[10px]">
                              <span className={a.status === "failed" ? "text-red-300" : a.status === "skipped" ? "text-amber-300" : "text-emerald-300"}>
                                {a.action_type}: {a.status}
                              </span>
                              {a.error ? <span className="ml-1 text-red-400">{a.error}</span> : null}
                            </li>
                          ))}
                        </ul>
                      </details>
                    ) : null}
                  </td>
                  <td className="py-1.5 pr-3">
                    <div className="flex flex-col items-start gap-1">
                      {props.canConfigure && canRetry(r) ? (
                        <Button
                          size="sm"
                          variant="secondary"
                          disabled={busyRunId !== null}
                          onClick={() => void retryRun(r)}
                        >
                          Retry failed
                        </Button>
                      ) : null}
                      {props.canConfigure && canReplay(r) ? (
                        <Button
                          size="sm"
                          variant="outline"
                          disabled={busyRunId !== null}
                          onClick={() => void previewReplay(r)}
                        >
                          Replay preview
                        </Button>
                      ) : null}
                      {replayPreview?.runId === r.id ? (
                        <Button
                          size="sm"
                          variant="danger"
                          disabled={busyRunId !== null}
                          onClick={() => void confirmReplay()}
                        >
                          Confirm replay ({formatNumber(replayPreview.actions)})
                        </Button>
                      ) : null}
                      {r.origin_run_id ? (
                        <Button
                          size="sm"
                          variant="ghost"
                          disabled={diffBusy !== null}
                          onClick={() => void openDiff(r)}
                        >
                          {diffBusy === r.id ? "Loading diff..." : "Diff vs origin"}
                        </Button>
                      ) : null}
                    </div>
                  </td>
                  <td className="py-1.5 text-xs text-slate-500">
                    <div>{shortTime(r.finished_at)}</div>
                    {r.error ? (
                      <div className="max-w-xs truncate text-red-300" title={r.error}>
                        {r.error}
                      </div>
                    ) : null}
                    {r.undelivered_alerts?.map((a, index) => (
                      <div key={index} className="mt-1 max-w-xs break-words text-amber-300" title={a.recipient}>
                        {a.kind} alert not delivered by {a.channel === "in_app" ? "in-app notification" : a.channel}
                        {a.recipient ? ` to ${a.recipient.slice(0, 8)}` : ""}: {a.reason}
                      </div>
                    ))}
                  </td>
                </tr>
                {diff?.child.id === r.id ? (
                  <tr>
                    <td colSpan={7} className="border-b border-slate-900 bg-slate-950/60 p-3">
                      <RunDiffPanel
                        origin={diff.origin}
                        child={diff.child}
                        filter={timelineFilter}
                        onFilter={setTimelineFilter}
                      />
                    </td>
                  </tr>
                ) : null}
                </Fragment>
              );
            })}
          </tbody>
        </table>
      )}

      <div className="mt-2 flex items-center gap-2 text-xs text-slate-500">
        <span>
          {total === 0 ? 0 : formatNumber(page * pageSize + 1)}-{formatNumber(Math.min(total, (page + 1) * pageSize))} of {formatNumber(total)}
        </span>
        <Button size="sm" variant="ghost" disabled={page === 0} onClick={() => setPage((p) => p - 1)}>
          Previous
        </Button>
        <Button
          size="sm"
          variant="ghost"
          disabled={(page + 1) * pageSize >= total}
          onClick={() => setPage((p) => p + 1)}
        >
          Next
        </Button>
      </div>
    </Card>
  );
}

// ---------------------------------------------------------------- alerts

function AlertsCard(props: { canConfigure: boolean; automationId: string; name: string; channels: string[] }) {
  const { workspaceId = "" } = useParams();
  const [state, setState] = useState<AutomationAlertState | null>(null);
  const [history, setHistory] = useState<AutomationAlertHistory[]>([]);
  const [total, setTotal] = useState(0);
  const [page, setPage] = useState(0);
  const [minutes, setMinutes] = useState("60");
  const [reason, setReason] = useState("");
  const [busy, setBusy] = useState(false);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState<string | null>(null);
  const [notice, setNotice] = useState<string | null>(null);
  const pageSize = 10;

  const load = useCallback(async () => {
    setLoading(true);
    setError(null);
    try {
      const [historyPage, alertState] = await Promise.all([
        listAutomationAlerts(props.automationId, { limit: pageSize, offset: page * pageSize }),
        getAutomationAlertState(props.automationId).catch(() => null),
      ]);
      setHistory(historyPage.items);
      setTotal(historyPage.total);
      setState(alertState);
    } catch (e) {
      setError(errText(e));
    } finally {
      setLoading(false);
    }
  }, [props.automationId, page]);

  useEffect(() => {
    void load();
  }, [load]);

  const muted = Boolean(state?.muted_until && new Date(state.muted_until).getTime() > Date.now());

  const mute = async () => {
    if (busy) return;
    setBusy(true);
    setError(null);
    try {
      const next = await muteAutomationAlerts(props.automationId, {
        minutes: Number(minutes) || undefined,
        reason: reason.trim() || undefined,
      });
      setState(next);
      setNotice(`Alerts muted until ${formatDateTime(next.muted_until) || "the snooze ends"}.`);
      await load();
    } catch (e) {
      setError(errText(e));
    } finally {
      setBusy(false);
    }
  };

  const unmute = async () => {
    if (busy) return;
    setBusy(true);
    setError(null);
    try {
      setState(await unmuteAutomationAlerts(props.automationId));
      setNotice("Alerts unmuted.");
    } catch (e) {
      setError(errText(e));
    } finally {
      setBusy(false);
    }
  };

  const testAlert = async () => {
    if (busy) return;
    setBusy(true);
    setError(null);
    try {
      await sendTestAutomationAlert(props.automationId);
      setNotice("Test alert sent and recorded.");
      await load();
    } catch (e) {
      setError(errText(e));
    } finally {
      setBusy(false);
    }
  };

  return (
    <Card className="p-4">
      <div className="mb-2 flex flex-wrap items-center gap-2">
        <h2 className="text-sm font-semibold text-slate-100">Alerts: {props.name}</h2>
        {props.canConfigure ? (
          <Button
            size="sm"
            variant="outline"
            className="ml-auto"
            disabled={busy || props.channels.length === 0}
            title={props.channels.length === 0 ? "Configure alert channels first" : "Send a labelled test alert"}
            onClick={() => void testAlert()}
          >
            Send test alert
          </Button>
        ) : null}
        <Button size="sm" variant="ghost" onClick={() => void load()}>Refresh</Button>
      </div>

      {error ? <Banner kind="error" text={error} /> : null}
      {notice ? <Banner kind="notice" text={notice} /> : null}

      <div className="mb-3 flex flex-wrap items-center gap-2 text-xs text-slate-400">
        <span>Status: <span className="text-slate-200">{state?.status ?? "no alerts yet"}</span></span>
        <span>· Consecutive failures: {formatNumber(state?.consecutive_failures ?? 0)}</span>
        {state?.last_run_id ? <span>· Last run <code>{state.last_run_id.slice(0, 8)}</code></span> : null}
        {muted ? (
          <Badge className="border-amber-700 text-amber-300">
            muted until {formatDateTime(state?.muted_until)}
          </Badge>
        ) : null}
      </div>

      {props.canConfigure ? (
        <div className="mb-3 flex flex-wrap items-end gap-2">
          <Field label="Snooze minutes">
            <Input
              aria-label="Snooze minutes"
              type="number"
              min={1}
              className="w-28"
              value={minutes}
              onChange={(event) => setMinutes(event.target.value)}
            />
          </Field>
          <Field label="Reason (optional)">
            <Input
              aria-label="Snooze reason"
              className="w-56"
              value={reason}
              onChange={(event) => setReason(event.target.value)}
            />
          </Field>
          <Button size="sm" variant="secondary" disabled={busy} onClick={() => void mute()}>Mute alerts</Button>
          <Button size="sm" variant="ghost" disabled={busy || !state?.muted_until} onClick={() => void unmute()}>
            Unmute
          </Button>
        </div>
      ) : null}

      {loading ? (
        <div className="flex items-center gap-2 p-2 text-sm text-slate-400"><Spinner label="" /> Loading alerts...</div>
      ) : history.length === 0 ? (
        <p className="text-sm text-slate-500">No alert history yet.</p>
      ) : (
        <table className="w-full text-sm">
          <thead>
            <tr className="border-b border-slate-800 text-left text-xs uppercase tracking-wide text-slate-500">
              <th className="py-1 pr-3 font-medium">When</th>
              <th className="py-1 pr-3 font-medium">Kind</th>
              <th className="py-1 pr-3 font-medium">Channels</th>
              <th className="py-1 pr-3 font-medium">Recipients</th>
              <th className="py-1 pr-3 font-medium">Run</th>
              <th className="py-1 font-medium">Detail</th>
            </tr>
          </thead>
          <tbody>
            {history.map((entry) => (
              <tr key={entry.id} className="border-b border-slate-900 align-top">
                <td className="py-1.5 pr-3 text-xs text-slate-500">
                  {formatDateTime(entry.created_at)}
                </td>
                <td className="py-1.5 pr-3">
                  <Badge className={entry.kind === "resolved" ? "border-emerald-700 text-emerald-300" : entry.kind === "test" ? "border-indigo-700 text-indigo-300" : "border-red-800 text-red-300"}>
                    {entry.kind}
                  </Badge>
                  {entry.suppressed ? <Badge className="ml-1 border-amber-700 text-amber-300">suppressed</Badge> : null}
                </td>
                <td className="py-1.5 pr-3 font-mono text-[11px] text-slate-400">
                  {entry.channels.length > 0 ? entry.channels.join(", ") : "-"}
                </td>
                <td className="py-1.5 pr-3 text-xs text-slate-400" title={entry.recipients.join(", ")}>
                  {formatNumber(entry.recipients.length)}
                </td>
                <td className="py-1.5 pr-3 text-xs">
                  {entry.run_id ? (
                    <Link
                      className="text-indigo-300 underline decoration-indigo-800 hover:text-indigo-200"
                      to={`/workspaces/${workspaceId}/automations?run=${entry.run_id}`}
                      title={entry.run_id}
                    >
                      Open run
                    </Link>
                  ) : (
                    <span className="text-slate-600">-</span>
                  )}
                </td>
                <td className="py-1.5 text-xs text-slate-500">{entry.detail || "-"}</td>
              </tr>
            ))}
          </tbody>
        </table>
      )}

      <div className="mt-2 flex items-center gap-2 text-xs text-slate-500">
        <span>{total === 0 ? 0 : formatNumber(page * pageSize + 1)}-{formatNumber(Math.min(total, (page + 1) * pageSize))} of {formatNumber(total)}</span>
        <Button size="sm" variant="ghost" disabled={page === 0} onClick={() => setPage((p) => p - 1)}>Previous</Button>
        <Button size="sm" variant="ghost" disabled={(page + 1) * pageSize >= total} onClick={() => setPage((p) => p + 1)}>Next</Button>
      </div>
    </Card>
  );
}

// ---------------------------------------------------------------- routing simulator

function RoutingSimulatorCard(props: { automationId: string; name: string }) {
  const [priority, setPriority] = useState("");
  const [typeKey, setTypeKey] = useState("");
  const [assignee, setAssignee] = useState("");
  const [boardId, setBoardId] = useState("");
  const [simulation, setSimulation] = useState<RoutingSimulation | null>(null);
  const [matrixPriorities, setMatrixPriorities] = useState("critical,high,medium,low");
  const [matrixTypes, setMatrixTypes] = useState("bug,task,feature");
  const [matrix, setMatrix] = useState<Array<{ task: SimulatedTask; sim: RoutingSimulation }>>([]);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [notice, setNotice] = useState<string | null>(null);
  const [confirmTest, setConfirmTest] = useState(false);

  const taskInput = () => ({
    priority: priority || undefined,
    type_key: typeKey.trim() || undefined,
    assignee_ids: assignee.trim() ? [assignee.trim()] : undefined,
    board_id: boardId.trim() || undefined,
  });

  const simulate = async () => {
    if (busy) return;
    setBusy(true);
    setError(null);
    try {
      setSimulation(await simulateAutomationRouting(props.automationId, taskInput()));
    } catch (e) {
      setError(errText(e));
    } finally {
      setBusy(false);
    }
  };

  const simulateMatrix = async () => {
    if (busy) return;
    const priorities = splitList(matrixPriorities);
    const types = splitList(matrixTypes);
    if (priorities.length === 0 || types.length === 0) {
      setError("Enter at least one priority and one type.");
      return;
    }
    setBusy(true);
    setError(null);
    try {
      const tasks = matrixTasks(priorities, types);
      const results = await Promise.all(
        tasks.map(async (task) => ({
          task,
          sim: await simulateAutomationRouting(props.automationId, {
            priority: task.priority || undefined,
            type_key: task.typeKey || undefined,
          }),
        })),
      );
      setMatrix(results);
    } catch (e) {
      setError(errText(e));
    } finally {
      setBusy(false);
    }
  };

  const sendTest = async () => {
    if (!confirmTest) {
      setConfirmTest(true);
      return;
    }
    if (busy) return;
    setBusy(true);
    setError(null);
    try {
      await sendTestAutomationAlert(props.automationId);
      setNotice("Test alert sent and recorded.");
      setConfirmTest(false);
    } catch (e) {
      setError(errText(e));
    } finally {
      setBusy(false);
    }
  };

  const priorities = splitList(matrixPriorities);
  const types = splitList(matrixTypes);
  const matrixByKey = new Map(matrix.map((row) => [`${row.task.priority}/${row.task.typeKey}`, row.sim]));

  return (
    <Card className="p-4">
      <div className="mb-2 flex flex-wrap items-center gap-2">
        <h2 className="text-sm font-semibold text-slate-100">Routing simulator: {props.name}</h2>
        <Button
          size="sm"
          variant={confirmTest ? "danger" : "outline"}
          className="ml-auto"
          disabled={busy}
          onClick={() => void sendTest()}
        >
          {confirmTest ? "Confirm send test alert" : "Send test alert"}
        </Button>
        {confirmTest ? (
          <Button size="sm" variant="ghost" onClick={() => setConfirmTest(false)}>Cancel</Button>
        ) : null}
      </div>

      {error ? <Banner kind="error" text={error} /> : null}
      {notice ? <Banner kind="notice" text={notice} /> : null}

      <div className="mb-3 grid gap-2 sm:grid-cols-2 xl:grid-cols-4">
        <Field label="Priority">
          <Select aria-label="Simulated priority" value={priority} onChange={(e) => setPriority(e.target.value)}>
            <option value="">Any priority</option>
            {["critical", "high", "medium", "low"].map((p) => <option key={p} value={p}>{p}</option>)}
          </Select>
        </Field>
        <Field label="Task type">
          <Input aria-label="Simulated task type" placeholder="bug" value={typeKey} onChange={(e) => setTypeKey(e.target.value)} />
        </Field>
        <NamedIdsField single kind="person" label="Assignee" ariaLabel="Simulated assignee" value={assignee} onChange={setAssignee} />
        <NamedIdsField single kind="board" label="Board" ariaLabel="Simulated board" value={boardId} onChange={setBoardId} />
      </div>
      <Button size="sm" variant="secondary" disabled={busy} onClick={() => void simulate()}>Simulate</Button>

      {simulation ? (
        <div className="mt-3 space-y-2 rounded border border-slate-800 bg-slate-950/40 p-3">
          <div className="flex flex-wrap items-center gap-2 text-xs text-slate-400">
            <span>
              Matched: {simulation.matched_rule < 0 ? "no rule (fallback)" : `rule ${simulation.matched_rule + 1}`}
            </span>
            <span>· Recipients: <code className="text-slate-200">{simulation.recipients.join(", ") || "none"}</code></span>
            <span>· Channels: {simulation.channels.length > 0 ? simulation.channels.join(", ") : "none"}</span>
          </div>
          <table className="w-full text-xs">
            <thead>
              <tr className="border-b border-slate-800 text-left uppercase tracking-wide text-slate-500">
                <th className="py-1 pr-3 font-medium">Candidate</th>
                <th className="py-1 pr-3 font-medium">Recipients</th>
                <th className="py-1 pr-3 font-medium">Used</th>
                <th className="py-1 font-medium">Why</th>
              </tr>
            </thead>
            <tbody>
              {simulation.fallback_chain.map((candidate, index) => (
                <tr key={`${candidate.source}-${index}`} className="border-b border-slate-900">
                  <td className="py-1 pr-3 text-slate-300">{candidate.source}</td>
                  <td className="py-1 pr-3 font-mono text-[11px] text-slate-400" title={candidate.recipients.join(", ")}>
                    {shortRecipients(candidate.recipients)}
                  </td>
                  <td className="py-1 pr-3">{candidate.used ? <Badge className="border-emerald-700 text-emerald-300">used</Badge> : "-"}</td>
                  <td className="py-1 text-slate-500">{candidate.reason}</td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      ) : null}

      <div className="mt-4 border-t border-slate-800 pt-3">
        <h3 className="mb-2 text-xs font-semibold uppercase tracking-wide text-slate-400">Matrix view</h3>
        <div className="mb-2 flex flex-wrap items-end gap-2">
          <Field label="Priorities">
            <Input
              aria-label="Matrix priorities"
              value={matrixPriorities}
              onChange={(e) => {
                setMatrixPriorities(e.target.value);
                setMatrix([]);
              }}
            />
          </Field>
          <Field label="Task types">
            <Input
              aria-label="Matrix task types"
              value={matrixTypes}
              onChange={(e) => {
                setMatrixTypes(e.target.value);
                setMatrix([]);
              }}
            />
          </Field>
          <Button size="sm" variant="secondary" disabled={busy} onClick={() => void simulateMatrix()}>Run matrix</Button>
        </div>
        {matrix.length > 0 ? (
          <div className="overflow-x-auto">
            <table className="text-xs">
              <thead>
                <tr>
                  <th className="px-2 py-1 text-left text-slate-500">priority \ type</th>
                  {types.map((type) => <th key={type} className="px-2 py-1 text-left text-slate-400">{type}</th>)}
                </tr>
              </thead>
              <tbody>
                {priorities.map((p) => (
                  <tr key={p}>
                    <th className="px-2 py-1 text-left font-medium text-slate-400">{p}</th>
                    {types.map((type) => {
                      const sim = matrixByKey.get(`${p}/${type}`);
                      return (
                        <td key={type} className="px-2 py-1">
                          {sim ? (
                            <span title={sim.recipients.join(", ")}>
                              {sim.matched_rule < 0 ? "fallback" : `rule ${sim.matched_rule + 1}`}
                              {" · "}{shortRecipients(sim.recipients)}
                            </span>
                          ) : <span className="text-slate-600">-</span>}
                        </td>
                      );
                    })}
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        ) : null}
      </div>
    </Card>
  );
}

// ---------------------------------------------------------------- run diff

function diffStateClass(state: string): string {
  switch (state) {
    case "failed": return "border-red-800 text-red-300";
    case "fixed": return "border-emerald-700 text-emerald-300";
    case "matching": return "border-slate-700 text-slate-400";
    case "skipped": return "border-amber-700 text-amber-300";
    default: return "border-indigo-700 text-indigo-300";
  }
}

function ActionSideView(props: { side?: { status: string; error?: string; startedAt?: string; finishedAt?: string | null } }) {
  if (!props.side) return <span className="text-slate-600">-</span>;
  return (
    <div className="space-y-0.5">
      <div className={props.side.status === "failed" ? "text-red-300" : "text-slate-300"}>{props.side.status}</div>
      {props.side.error ? <div className="max-w-xs text-[10px] text-red-400">{props.side.error}</div> : null}
      <div className="text-[10px] text-slate-600">
        {props.side.startedAt ? String(props.side.startedAt).slice(11, 19) : "-"}
        {" → "}
        {props.side.finishedAt ? String(props.side.finishedAt).slice(11, 19) : "-"}
      </div>
    </div>
  );
}

function RunDiffPanel(props: {
  origin: AutomationRun;
  child: AutomationRun;
  filter: TimelineFilter;
  onFilter: (filter: TimelineFilter) => void;
}) {
  const rows: ActionDiffRow[] = diffRunActions(props.origin, props.child);
  const events: TimelineEvent[] = runTimeline(props.child);
  const visible = filterTimeline(events, props.filter);
  const actionTypes = timelineActionTypes(events);
  const statuses = Array.from(new Set(events.flatMap((event) => (event.status ? [event.status] : [])))).sort();

  return (
    <div className="space-y-3">
      <div className="flex flex-wrap items-center gap-2 text-xs text-slate-400">
        <span>
          Origin <code className="text-slate-300">{props.origin.id.slice(0, 8)}</code> →{" "}
          <span className="uppercase text-indigo-300">{props.child.kind ?? "child"}</span>{" "}
          <code className="text-slate-300">{props.child.id.slice(0, 8)}</code>
        </span>
        <Badge className={diffStateClass(props.child.status)}>{props.child.status}</Badge>
        {props.child.error ? <span className="text-red-300">{props.child.error}</span> : null}
      </div>

      <table className="w-full text-sm">
        <thead>
          <tr className="border-b border-slate-800 text-left text-xs uppercase tracking-wide text-slate-500">
            <th className="py-1 pr-3 font-medium">Action</th>
            <th className="py-1 pr-3 font-medium">Origin</th>
            <th className="py-1 pr-3 font-medium">{props.child.kind ?? "child"}</th>
            <th className="py-1 font-medium">Diff</th>
          </tr>
        </thead>
        <tbody>
          {rows.map((row) => (
            <tr key={row.index} className="border-b border-slate-900 align-top">
              <td className="py-1.5 pr-3 font-mono text-xs text-slate-300">
                #{row.index} {row.actionType}
              </td>
              <td className="py-1.5 pr-3 text-xs"><ActionSideView side={row.origin} /></td>
              <td className="py-1.5 pr-3 text-xs"><ActionSideView side={row.child} /></td>
              <td className="py-1.5">
                <Badge className={diffStateClass(row.state)}>{row.state}</Badge>
              </td>
            </tr>
          ))}
        </tbody>
      </table>

      <div>
        <div className="mb-2 flex flex-wrap items-center gap-2">
          <h3 className="text-xs font-semibold uppercase tracking-wide text-slate-400">Outcome timeline</h3>
          <Select
            aria-label="Timeline phase"
            className="h-7 w-28"
            value={props.filter.phase}
            onChange={(event) => props.onFilter({ ...props.filter, phase: event.target.value as TimelineFilter["phase"] })}
          >
            <option value="all">All events</option>
            <option value="started">Started</option>
            <option value="finished">Finished</option>
          </Select>
          <Select
            aria-label="Timeline action"
            className="h-7 w-36"
            value={props.filter.actionType}
            onChange={(event) => props.onFilter({ ...props.filter, actionType: event.target.value })}
          >
            <option value="">Any action</option>
            {actionTypes.map((type) => <option key={type} value={type}>{type}</option>)}
          </Select>
          <Select
            aria-label="Timeline status"
            className="h-7 w-32"
            value={props.filter.status}
            onChange={(event) => props.onFilter({ ...props.filter, status: event.target.value })}
          >
            <option value="">Any status</option>
            {statuses.map((status) => <option key={status} value={status}>{status}</option>)}
          </Select>
        </div>
        <ol className="space-y-0.5">
          {visible.map((event) => (
            <li key={event.id} className="flex items-center gap-2 font-mono text-[11px]">
              <span className="w-16 shrink-0 tabular-nums text-slate-600">{String(event.at).slice(11, 19)}</span>
              <span className="text-slate-400">{event.kind.replace(/_/g, " ")}</span>
              <span className="text-slate-300">{event.label}</span>
            </li>
          ))}
          {visible.length === 0 ? <li className="text-[11px] text-slate-600">No events match.</li> : null}
        </ol>
      </div>
    </div>
  );
}

// ---------------------------------------------------------------- create

/** A config with every required key, or the first optional one. */
function configExample(fields: AutomationCatalog["actions"][number]["config"]): string {
  const required = fields.filter((field) => field.required);
  const shown = required.length > 0 ? required : fields.slice(0, 1);
  return JSON.stringify(Object.fromEntries(shown.map((field) => [field.key, "..."])));
}

/** Exported for the focused tests. */
export function CreateAutomationDialog(props: {
  draft?: RuleDraft;
  onClose: () => void;
  onCreated: (msg: string, id?: string) => void | Promise<void>;
}) {
  const [draft] = useState(() => props.draft && toAutomationLocal({ ...props.draft, id: "draft", tenant_id: "" }));
  return <RuleDialog draft={draft} onClose={props.onClose} onSaved={props.onCreated} />;
}

/** Loads the rule as it is now and opens the form filled with it. */
export function EditAutomationDialog(props: {
  automationId: string;
  onClose: () => void;
  onSaved: (msg: string) => void | Promise<void>;
}) {
  const { automationId } = props;
  const [loaded, setLoaded] = useState<{ rule: AutomationLocal; catalog: AutomationCatalog } | null>(null);
  const [error, setError] = useState<string | null>(null);
  const [attempt, setAttempt] = useState(0);

  useEffect(() => {
    let active = true;
    setError(null);
    Promise.all([getAutomation(automationId), getAutomationCatalog()])
      .then(([def, catalog]) => { if (active) setLoaded({ rule: toAutomationLocal(def), catalog }); })
      .catch((e) => { if (active) setError(errText(e)); });
    return () => { active = false; };
  }, [automationId, attempt]);

  if (loaded) {
    return (
      <RuleDialog
        key={loaded.rule.def.version}
        rule={loaded.rule}
        catalog={loaded.catalog}
        onClose={props.onClose}
        onSaved={props.onSaved}
        onReload={(def) => setLoaded({ ...loaded, rule: toAutomationLocal(def) })}
      />
    );
  }
  return (
    <Dialog open onClose={props.onClose} title="Edit automation rule">
      {error ? (
        <>
          <Banner kind="error" text={`Could not load the rule: ${error}`} />
          <Button variant="secondary" onClick={() => setAttempt(attempt + 1)}>Try again</Button>
        </>
      ) : (
        <div className="flex items-center gap-2 text-sm text-slate-400"><Spinner label="" /> Loading rule…</div>
      )}
    </Dialog>
  );
}

/** Actions with fields of their own instead of a JSON config. */
const PICKER_ACTIONS = ["create_task", "assign_user"];

/** The rule form. With `rule` it edits that one, otherwise it creates one, from `draft` if given. */
function RuleDialog(props: {
  rule?: AutomationLocal;
  draft?: AutomationLocal;
  catalog?: AutomationCatalog;
  onClose: () => void;
  onSaved: (msg: string, id?: string) => void | Promise<void>;
  onReload?: (latest: AutomationDef) => void;
}) {
  const { rule, draft } = props;
  const initial = rule ?? draft;
  const [key, setKey] = useState(initial?.key ?? "");
  const [name, setName] = useState(initial?.name ?? "");
  const [description, setDescription] = useState(initial?.description ?? "");
  const [triggerType, setTriggerType] = useState<string>(initial?.trigger_type ?? "task_assigned");
  const [triggerConfig, setTriggerConfig] = useState(initial?.trigger_config ?? "");
  const [conditions, setConditions] = useState<ConditionRow[]>(initial?.conditions ?? [
    { type: "field", field: "", op: "equals", value: "" },
  ]);
  const [actions, setActions] = useState<ActionRow[]>(initial?.actions ?? [{ type: "send_notification", config: "" }]);
  const [maxRuns, setMaxRuns] = useState(String(initial?.max_runs_per_hour ?? ""));
  const [alertChannels, setAlertChannels] = useState<string[]>(initial?.alert_channels ?? []);
  const [alertAfter, setAlertAfter] = useState(String(initial?.alert_after_failures ?? ""));
  const [alertCooldown, setAlertCooldown] = useState(initial?.alert_cooldown ?? "");
  const [alertRecipients, setAlertRecipients] = useState(initial?.alert_recipients ?? "");
  const [alertDigest, setAlertDigest] = useState(initial?.alert_digest ?? "");
  const [escalationAfter, setEscalationAfter] = useState(String(initial?.alert_escalation_after ?? ""));
  const [escalationRecipients, setEscalationRecipients] = useState(initial?.alert_escalation_recipients ?? "");
  const [escalationWebhook, setEscalationWebhook] = useState(initial?.alert_escalation_webhook ?? false);
  const [quietStart, setQuietStart] = useState(initial?.quiet_start ?? "");
  const [quietEnd, setQuietEnd] = useState(initial?.quiet_end ?? "");
  const [quietTimezone, setQuietTimezone] = useState(initial?.quiet_timezone ?? "");
  const [alertRouting, setAlertRouting] = useState(initial?.alert_routing ?? "");
  const [alertFallback, setAlertFallback] = useState(initial?.alert_fallback_recipients ?? "");
  const [catalog, setCatalog] = useState<AutomationCatalog | null>(props.catalog ?? null);
  const [catalogError, setCatalogError] = useState<string | null>(null);
  const [routingSchema, setRoutingSchema] = useState<Record<string, unknown> | null>(null);
  const [importText, setImportText] = useState("");
  const [importMode, setImportMode] = useState<ImportMode>("merge");
  const [importPreview, setImportPreview] = useState<ApplyResult | null>(null);
  const [importIssues, setImportIssues] = useState<ValidationIssue[]>([]);
  const [importNotice, setImportNotice] = useState<string | null>(null);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);
  // Someone else's version, found when saving this one was refused.
  const [latest, setLatest] = useState<AutomationDef | null>(null);
  // Rows are replaced when edited, so a row that is still in here is unchanged:
  // it is saved exactly as the server sent it, and its problem still applies.
  const [stored] = useState(() => {
    const problems = sortProblems(initial?.problems ?? []);
    return {
      problems,
      rows: new Map<ConditionRow | ActionRow, unknown>([
        ...(initial?.conditions ?? []).map((row, i) => [row, initial?.def.conditions?.[i]] as const),
        ...(initial?.actions ?? []).map((row, i) => [row, initial?.def.actions[i]] as const),
      ]),
      actionProblems: new Map((initial?.actions ?? []).map((row, i) => [row, problems.actions.get(i)])),
    };
  });
  const errorId = useId();
  const keyRef = useRef<HTMLInputElement>(null);
  const nameRef = useRef<HTMLInputElement>(null);
  const [routingWarnings, setRoutingWarnings] = useState<RoutingWarning[]>([]);
  const [routingChecked, setRoutingChecked] = useState(false);
  const [routingError, setRoutingError] = useState<string | null>(null);
  const [routingBusy, setRoutingBusy] = useState(false);

  // Every routing edit (textarea or structured panel) goes through here so
  // warnings from an older rule set never linger.
  const changeRouting = (next: string) => {
    setAlertRouting(next);
    setRoutingWarnings([]);
    setRoutingChecked(false);
    setRoutingError(null);
  };

  const checkRouting = async () => {
    let parsed: unknown = [];
    if (alertRouting.trim()) {
      try {
        parsed = JSON.parse(alertRouting);
      } catch {
        setRoutingError("Routing JSON is not valid JSON.");
        setRoutingWarnings([]);
        setRoutingChecked(false);
        return;
      }
    }
    setRoutingError(null);
    setRoutingChecked(false);
    setRoutingBusy(true);
    try {
      const warnings = await analyzeAutomationRouting({
        alert_routing: parsed,
        alert_fallback_recipients: idList(alertFallback),
        alert_recipients: idList(alertRecipients),
      });
      setRoutingWarnings(warnings);
      setRoutingChecked(true);
    } catch (e) {
      setRoutingError(errText(e));
    } finally {
      setRoutingBusy(false);
    }
  };

  const previewImport = () => {
    const imported = parseRoutingImport(importText);
    if (hasImportErrors(imported.issues)) {
      setImportIssues(imported.issues);
      setImportPreview(null);
      return;
    }
    const current = parseRoutingImport(alertRouting);
    if (hasImportErrors(current.issues)) {
      setImportIssues([
        ...imported.issues,
        ...current.issues.map((issue) => ({ ...issue, path: `current${issue.path}` })),
      ]);
      setImportPreview(null);
      return;
    }
    setImportIssues([
      ...imported.issues,
      ...current.issues.map((issue) => ({ ...issue, path: `current${issue.path}` })),
    ]);
    setImportNotice(null);
    setImportPreview(applyRoutingImport(current.rules, imported.rules, importMode));
  };

  const applyImport = () => {
    if (!importPreview || importPreview.rolledBack) return;
    setAlertRouting(exportRoutingRules(importPreview.rules));
    setImportPreview(null);
    setImportText("");
    setImportNotice(`Applied ${importMode} import (${formatNumber(importPreview.rules.length)} rules).`);
  };

  const exportRouting = async () => {
    try {
      await navigator.clipboard?.writeText(exportRoutingRules(parseRoutingImport(alertRouting).rules));
      setImportNotice("Routing JSON copied to the clipboard.");
    } catch {
      setImportNotice("Clipboard unavailable; use the JSON field directly.");
    }
  };

  const givenCatalog = props.catalog;
  useEffect(() => {
    if (givenCatalog) return;
    let active = true;
    getAutomationCatalog()
      .then((loaded) => { if (active) setCatalog(loaded); })
      .catch((e) => { if (active) setCatalogError(errText(e)); });
    return () => { active = false; };
  }, [givenCatalog]);

  // Save is at the end of a long form, the message at its start.
  useEffect(() => {
    if (error) document.getElementById(errorId)?.scrollIntoView?.({ block: "nearest" });
  }, [error, errorId]);

  // Actions on a card are no use after a trigger that is not about one.
  const actionsFor = (trigger: string) => {
    const aboutCard = catalog?.triggers.find((t) => t.type === trigger)?.about_card ?? true;
    return (catalog?.actions ?? []).filter((action) =>
      (aboutCard || !action.needs_card) && !action.not_with?.includes(trigger));
  };
  const actionOptions = actionsFor(triggerType);

  const changeTrigger = (next: string) => {
    setTriggerType(next);
    // A schedule or a WIP limit is no config for another trigger, nor the other way round.
    if ([next, triggerType].some((type) => type === "scheduled" || type === "wip_limit_exceeded")) {
      setTriggerConfig(next === initial?.trigger_type ? initial.trigger_config : next === "scheduled" ? defaultSchedule() : "");
    }
    // An existing rule's actions stay, marked as not available, for the user to change.
    if (rule) return;
    const allowed = actionsFor(next);
    setActions(actions.map((a) =>
      allowed.length === 0 || allowed.some((option) => option.type === a.type)
        ? a
        : { type: allowed[0].type, config: "" }));
  };

  useEffect(() => {
    let active = true;
    getRoutingRuleSchema()
      .then((schema) => { if (active) setRoutingSchema(schema); })
      .catch(() => { if (active) setRoutingSchema(null); });
    return () => { active = false; };
  }, []);

  const problemOf = (action: ActionRow) => {
    const problem = stored.actionProblems.get(action);
    // That one depends on the trigger as well.
    return triggerType !== rule?.trigger_type && /needs a card, but trigger|cannot be used with trigger/.test(problem ?? "") ? undefined : problem;
  };
  // Another board or column solves what is wrong with a WIP limit.
  const triggerProblems = triggerType === rule?.trigger_type &&
    (triggerType !== "wip_limit_exceeded" || triggerConfig === rule.trigger_config) ? stored.problems.trigger : [];
  const problemRow = triggerProblems.length > 0 ? -1 : actions.findIndex((a) => stored.actionProblems.get(a));

  const submit = async (over?: AutomationDef) => {
    // `over` is the version to replace: the one opened, unless the user chose
    // to replace a newer one.
    const base = over ?? rule?.def;
    if (!key.trim() || !name.trim() || !triggerType) {
      setError("Key, name and trigger type are required.");
      (!key.trim() ? keyRef.current : !name.trim() ? nameRef.current : null)?.focus();
      return;
    }
    let tConfig: unknown;
    if (triggerConfig.trim()) {
      try {
        tConfig = JSON.parse(triggerConfig);
      } catch {
        setError("Trigger config must be valid JSON.");
        return;
      }
    }
    setBusy(true);
    setError(null);
    try {
      const form: Record<string, unknown> = {
        name: name.trim(),
        description: description.trim(),
        trigger: { type: triggerType, ...(tConfig !== undefined ? { config: tConfig } : {}) },
        conditions: (triggerType === "scheduled" ? [] : conditions)
          .filter((c) => c.type)
          .map((c) => {
            if (stored.rows.has(c)) return stored.rows.get(c);
            const entry: Record<string, unknown> = { type: c.type };
            if (c.field) entry.field = c.field;
            if (c.op) entry.op = c.op;
            if (c.value.trim() && c.op !== "empty" && c.op !== "not_empty") {
              try {
                entry.value = JSON.parse(c.value);
              } catch {
                entry.value = c.value;
              }
            }
            return entry;
          }),
        actions: actions
          .filter((a) => a.type)
          .map((a) => {
            if (stored.rows.has(a)) return stored.rows.get(a);
            const entry: Record<string, unknown> = { type: a.type };
            if (a.config.trim()) {
              try {
                entry.config = JSON.parse(a.config);
              } catch {
                entry.config = a.config;
              }
            }
            return entry;
          }),
        execution_policy: {
          ...(maxRuns ? { max_runs_per_hour: Number(maxRuns) } : {}),
          ...(alertChannels.length > 0 ? { alert_channels: alertChannels } : {}),
          ...(alertAfter ? { alert_after_failures: Number(alertAfter) } : {}),
          ...(alertCooldown.trim() ? { alert_cooldown: alertCooldown.trim() } : {}),
          ...(alertRecipients.trim()
            ? { alert_recipients: idList(alertRecipients) }
            : {}),
          ...(alertDigest ? { alert_digest: alertDigest } : {}),
          ...(escalationAfter ? { alert_escalation_after: Number(escalationAfter) } : {}),
          ...(escalationRecipients.trim()
            ? { alert_escalation_recipients: idList(escalationRecipients) }
            : {}),
          ...(escalationWebhook ? { alert_escalation_webhook: true } : {}),
          ...(quietStart || quietEnd
            ? { quiet_hours: { start: quietStart, end: quietEnd, ...(quietTimezone.trim() ? { timezone: quietTimezone.trim() } : {}) } }
            : {}),
          ...(alertRouting.trim() ? { alert_routing: (() => { try { return JSON.parse(alertRouting); } catch { return alertRouting; } })() } : {}),
          ...(alertFallback.trim()
            ? { alert_fallback_recipients: idList(alertFallback) }
            : {}),
        },
      };
      if (base) {
        await api.put(`/automations/${base.id}`, ruleBody(base, {
          ...form, execution_policy: mergePolicy(base, form.execution_policy as Record<string, unknown>),
        }));
        await props.onSaved(`Rule "${name.trim()}" saved.`);
      } else {
        const enabled = draft?.enabled ?? true;
        const id = await createRule({
          key: key.trim(), enabled, ...form,
          ...(draft?.workspace_id ? { workspace_id: draft.workspace_id } : {}),
          ...(draft ? { execution_policy: mergePolicy(draft.def, form.execution_policy as Record<string, unknown>) } : {}),
        });
        await props.onSaved(`Automation "${name.trim()}" created ${enabled ? "and enabled" : "and switched off"}.`, id);
      }
    } catch (e) {
      if (base && isStale(e)) {
        try {
          const current = await getAutomation(base.id);
          setLatest(current);
          setError(changedByOthers(rule?.def ?? base, current, "Nothing was saved, and your changes are still in the form."));
        } catch (loadError) {
          setError(`${CHANGED} Nothing was saved. Their version could not be loaded: ${errText(loadError)}`);
        }
        return;
      }
      setError(errText(e));
      // The server rejected the rule: send the user to the first field that
      // still needs input instead of leaving focus on the submit button.
      (!key.trim() ? keyRef.current : !name.trim() ? nameRef.current : null)?.focus();
    } finally {
      setBusy(false);
    }
  };

  return (
    <Dialog
      open
      onClose={props.onClose}
      title={rule ? "Edit automation rule" : "New automation rule"}
    >
      <div className="space-y-3">
        {error ? <Banner id={errorId} kind="error" text={error} /> : null}
        {latest ? (
          <div className="flex flex-wrap gap-2">
            <Button size="sm" variant="secondary" disabled={busy} onClick={() => props.onReload?.(latest)}>
              Discard my changes and load theirs
            </Button>
            <Button size="sm" variant="danger" disabled={busy} onClick={() => void submit(latest)}>
              Replace theirs with mine
            </Button>
          </div>
        ) : null}
        {catalogError ? (
          <Banner kind="error" text={`Could not load the available triggers and actions: ${catalogError}`} />
        ) : null}
        <div className="grid grid-cols-2 gap-3">
          <Field label="Key (stable identifier)" hint={rule ? "The key cannot be changed." : undefined}>
            <Input
              ref={keyRef}
              aria-invalid={error && !key.trim() ? true : undefined}
              aria-describedby={error && !key.trim() ? errorId : undefined}
              value={key}
              readOnly={!!rule}
              onChange={(e) => setKey(e.target.value)}
              placeholder="stale_bug_escalation"
            />
          </Field>
          <Field label="Name">
            <Input
              ref={nameRef}
              data-autofocus={rule && triggerProblems.length === 0 && problemRow < 0 ? true : undefined}
              aria-invalid={error && !name.trim() ? true : undefined}
              aria-describedby={error && !name.trim() ? errorId : undefined}
              value={name}
              onChange={(e) => setName(e.target.value)}
            />
          </Field>
        </div>
        <Field label="Description">
          <Textarea rows={2} value={description} onChange={(e) => setDescription(e.target.value)} />
        </Field>
        <div className="grid grid-cols-2 gap-3">
          <div>
          <Field label="Trigger type">
            <Select
              value={triggerType}
              onChange={(e) => changeTrigger(e.target.value)}
              disabled={!catalog}
              data-autofocus={triggerProblems.length > 0 ? true : undefined}
              aria-invalid={triggerProblems.length > 0 ? true : undefined}
              aria-describedby={triggerProblems.length > 0 ? `${errorId}-trigger` : undefined}
            >
              {initial && catalog && !catalog.triggers.some((t) => t.type === triggerType) ? (
                <option value={triggerType}>{triggerType} (not available)</option>
              ) : null}
              {(catalog?.triggers ?? []).map((t) => (
                <option key={t.type} value={t.type}>{t.type}</option>
              ))}
            </Select>
          </Field>
            {triggerProblems.length > 0 ? <Problem id={`${errorId}-trigger`} text={triggerProblems.join(" ")} /> : null}
          </div>
          <Field label="Max runs per hour (optional)">
            <Input type="number" min={1} value={maxRuns} onChange={(e) => setMaxRuns(e.target.value)} />
          </Field>
          <Field label="Alert channels">
            <div className="flex flex-wrap items-center gap-3 text-sm text-slate-300">
              {["in_app", "email", "webhook"].map((channel) => (
                <label key={channel} className="flex items-center gap-1">
                  <input
                    type="checkbox"
                    checked={alertChannels.includes(channel)}
                    onChange={() =>
                      setAlertChannels((current) =>
                        current.includes(channel)
                          ? current.filter((item) => item !== channel)
                          : [...current, channel],
                      )
                    }
                  />
                  {channel}
                </label>
              ))}
            </div>
          </Field>
          <Field label="Alert after failures (optional)">
            <Input type="number" min={1} value={alertAfter} onChange={(e) => setAlertAfter(e.target.value)} />
          </Field>
          <Field label="Alert cooldown (optional, e.g. 30m)">
            <Input value={alertCooldown} onChange={(e) => setAlertCooldown(e.target.value)} />
          </Field>
          <NamedIdsField kind="person" label="Alert recipients (optional)" value={alertRecipients} onChange={setAlertRecipients} />
          <Field label="Alert digest">
            <Select value={alertDigest} onChange={(e) => setAlertDigest(e.target.value)}>
              <option value="">Send immediately</option>
              <option value="hourly">Hourly digest</option>
              <option value="daily">Daily digest</option>
            </Select>
          </Field>
          <Field label="Escalate after failures (optional)">
            <Input type="number" min={1} value={escalationAfter} onChange={(e) => setEscalationAfter(e.target.value)} />
          </Field>
          <NamedIdsField kind="person" label="Escalation recipients (optional)" value={escalationRecipients} onChange={setEscalationRecipients} />
          <Field label="Escalation webhook">
            <label className="flex items-center gap-1 text-sm text-slate-300">
              <input type="checkbox" checked={escalationWebhook} onChange={(e) => setEscalationWebhook(e.target.checked)} />
              also send escalations to webhooks
            </label>
          </Field>
          <Field label="Quiet hours start (HH:MM)">
            <Input placeholder="22:00" value={quietStart} onChange={(e) => setQuietStart(e.target.value)} />
          </Field>
          <Field label="Quiet hours end (HH:MM)">
            <Input placeholder="07:00" value={quietEnd} onChange={(e) => setQuietEnd(e.target.value)} />
          </Field>
          <Field label="Quiet hours timezone (optional)">
            <Input placeholder="UTC" value={quietTimezone} onChange={(e) => setQuietTimezone(e.target.value)} />
          </Field>
          <NamedIdsField kind="person" label="Fallback recipients (optional)" value={alertFallback} onChange={setAlertFallback} />
          <Field label="Alert routing rules (ordered, optional)">
            <RoutingRuleEditor
              value={alertRouting}
              onChange={(value) => {
                changeRouting(value);
                setImportPreview(null);
              }}
              schema={routingSchema}
            />
            <div className="mt-2">
              <RoutingTransferPanel
                tenantId={getSessionIdentity()?.tenant_id ?? "local"}
                rulesetKey={key.trim() || "new-automation"}
              />
              <RoutingRulesPanel value={alertRouting} onChange={changeRouting} />
              <RoutingVersionsPanel
                value={alertRouting}
                onChange={changeRouting}
                tenantId={getSessionIdentity()?.tenant_id ?? "local"}
                rulesetKey={key.trim() || "new-automation"}
              />
              <RoutingPinsPanel
                value={alertRouting}
                tenantId={getSessionIdentity()?.tenant_id ?? "local"}
                rulesetKey={key.trim() || "new-automation"}
              />
            </div>
            <div className="mt-1 flex flex-wrap items-center gap-2">
              <Button
                size="sm"
                variant="ghost"
                type="button"
                disabled={routingBusy}
                onClick={() => void checkRouting()}
              >
                {routingBusy ? "Checking…" : "Check conflicts"}
              </Button>
              {routingError ? <span role="alert" className="text-[11px] text-red-300">{routingError}</span> : null}
              {routingChecked && routingWarnings.length === 0 ? (
                <span className="text-[11px] text-emerald-300">No routing conflicts.</span>
              ) : null}
            </div>
            {routingWarnings.length > 0 ? (
              <ul aria-label="Routing warnings" className="mt-1 space-y-1">
                {routingWarnings.map((warning, index) => (
                  <li key={`${warning.code}-${warning.rule_index}-${index}`} className="flex items-start gap-1.5 text-[11px]">
                    <Badge className="border-amber-700 text-amber-300">{warning.code}</Badge>
                    <span className="text-amber-200">{warning.message}</span>
                  </li>
                ))}
              </ul>
            ) : null}
            <div className="mt-2 space-y-1.5 rounded border border-slate-800 bg-slate-950/40 p-2">
              <div className="flex flex-wrap items-center gap-2">
                <span className="text-[10px] font-semibold uppercase tracking-wide text-slate-500">
                  Import / export
                </span>
                <Select
                  aria-label="Import mode"
                  className="h-7 w-28"
                  value={importMode}
                  onChange={(e) => {
                    setImportMode(e.target.value as ImportMode);
                    setImportPreview(null);
                  }}
                >
                  <option value="merge">Merge</option>
                  <option value="replace">Replace</option>
                </Select>
                <Button size="sm" type="button" variant="ghost" onClick={() => void exportRouting()}>
                  Copy routing JSON
                </Button>
              </div>
              <Textarea
                aria-label="Import routing JSON"
                rows={3}
                className="font-mono"
                placeholder="Paste an exported routing JSON array..."
                value={importText}
                onChange={(e) => {
                  setImportText(e.target.value);
                  setImportPreview(null);
                  setImportIssues([]);
                }}
              />
              <div className="flex flex-wrap items-center gap-2">
                <Button size="sm" type="button" variant="secondary" onClick={previewImport}>
                  Preview import
                </Button>
                {importPreview ? (
                  <Button
                    size="sm"
                    type="button"
                    variant={importPreview.rolledBack ? "ghost" : "primary"}
                    disabled={importPreview.rolledBack}
                    onClick={applyImport}
                  >
                    Apply {importMode}
                  </Button>
                ) : null}
                {importNotice ? <span className="text-[11px] text-emerald-300">{importNotice}</span> : null}
              </div>
              {importIssues.length > 0 ? (
                <ul aria-label="Import issues" className="space-y-0.5">
                  {importIssues.map((issue, index) => (
                    <li
                      key={`${issue.path}-${index}`}
                      className={issue.severity === "warning" ? "text-[11px] text-amber-300" : "text-[11px] text-red-300"}
                    >
                      <code>{issue.path}</code>: {issue.message}
                    </li>
                  ))}
                </ul>
              ) : null}
              {importPreview ? (
                <div className="space-y-1">
                  {importPreview.rolledBack ? (
                    <p role="alert" className="text-[11px] text-red-300">
                      Import rolled back: {importPreview.error}
                    </p>
                  ) : (
                    <p className="text-[11px] text-slate-400">
                      {formatNumber(importPreview.rules.length)} rules after {importPreview.mode};{" "}
                      {formatNumber(importPreview.conflicts.length)} conflict(s) to review.
                    </p>
                  )}
                  {importPreview.conflicts.length > 0 ? (
                    <ul aria-label="Import conflicts" className="space-y-0.5">
                      {importPreview.conflicts.map((conflict, index) => (
                        <li key={`${conflict.code}-${index}`} className="text-[11px] text-amber-300">
                          <span className="uppercase">{conflict.code}</span>: {conflict.message}
                        </li>
                      ))}
                    </ul>
                  ) : null}
                </div>
              ) : null}
            </div>
          </Field>
        </div>
        {triggerType === "scheduled" ? (
          <ScheduleFields value={triggerConfig} onChange={setTriggerConfig} />
        ) : triggerType === "wip_limit_exceeded" ? (
          <WIPLimitFields
            value={triggerConfig}
            onChange={setTriggerConfig}
            describedBy={triggerProblems.length > 0 ? `${errorId}-trigger` : undefined}
          />
        ) : (
          <Field label="Trigger config (JSON, optional)">
            <Textarea rows={2} className="font-mono" value={triggerConfig} onChange={(e) => setTriggerConfig(e.target.value)} />
          </Field>
        )}

        {/* Conditions are about a card or an event; a schedule has neither. */}
        <div hidden={triggerType === "scheduled"}>
          <h3 className="mb-1 text-xs font-semibold uppercase tracking-wide text-slate-400">Conditions</h3>
          <div className="space-y-2">
            {conditions.map((c, i) => (
              <div key={i} className="flex flex-wrap items-center gap-2">
                {c.type === "and" || c.type === "or" || c.type === "not" ? (
                  <div className="min-w-0 flex-1 rounded border border-slate-800 bg-slate-950 p-2 text-xs text-slate-400">
                    <p>Group &quot;{c.type}&quot;: kept as it is on save. This form cannot change groups.</p>
                    <pre tabIndex={0} aria-label={`Condition ${i + 1} group`} className="mt-1 max-h-24 overflow-auto">
                      {JSON.stringify(stored.rows.get(c), null, 2)}
                    </pre>
                  </div>
                ) : (<>
                <Select
                  className="w-36"
                  value={c.type}
                  onChange={(e) => {
                    const next = [...conditions];
                    next[i] = { ...c, type: e.target.value };
                    setConditions(next);
                  }}
                >
                  {CONDITION_TYPES.map((t) => (
                    <option key={t} value={t}>{t}</option>
                  ))}
                </Select>
                <Input
                  className="w-44"
                  placeholder="field"
                  value={c.field}
                  onChange={(e) => {
                    const next = [...conditions];
                    next[i] = { ...c, field: e.target.value };
                    setConditions(next);
                  }}
                />
                <Select
                  className="w-36"
                  value={c.op}
                  onChange={(e) => {
                    const next = [...conditions];
                    next[i] = { ...c, op: e.target.value };
                    setConditions(next);
                  }}
                >
                  {CONDITION_OPS.map((o) => (
                    <option key={o} value={o}>{o}</option>
                  ))}
                </Select>
                <Input
                  className="w-40"
                  placeholder="value (JSON ok)"
                  value={c.value}
                  onChange={(e) => {
                    const next = [...conditions];
                    next[i] = { ...c, value: e.target.value };
                    setConditions(next);
                  }}
                />
                </>)}
                <button
                  type="button"
                  className="inline-flex min-h-6 min-w-6 items-center justify-center text-xs text-red-400 hover:text-red-300"
                  onClick={() => setConditions(conditions.filter((_, idx) => idx !== i))}
                >
                  remove
                </button>
              </div>
            ))}
          </div>
          <Button
            size="sm"
            variant="secondary"
            className="mt-2"
            onClick={() => setConditions([...conditions, { type: "field", field: "", op: "equals", value: "" }])}
          >
            + Add condition
          </Button>
        </div>

        <div>
          <h3 className="mb-1 text-xs font-semibold uppercase tracking-wide text-slate-400">Actions</h3>
          {actions.length === 0 ? stored.problems.other.map((problem) => <Problem key={problem} text={problem} />) : null}
          <div className="space-y-2">
            {actions.map((a, i) => {
              const fields = catalog?.actions.find((option) => option.type === a.type)?.config ?? [];
              const problem = problemOf(a);
              const problemId = `${errorId}-action-${i}-problem`;
              return (
              <div key={i} className="flex flex-wrap items-start gap-2">
                <Select
                  aria-label={`Action ${i + 1} type`}
                  data-autofocus={i === problemRow ? true : undefined}
                  aria-invalid={problem ? true : undefined}
                  aria-describedby={problem ? problemId : undefined}
                  disabled={!catalog}
                  className="w-52"
                  value={a.type}
                  onChange={(e) => {
                    const next = [...actions];
                    next[i] = { type: e.target.value, config: PICKER_ACTIONS.includes(e.target.value) || PICKER_ACTIONS.includes(a.type) ? "" : a.config };
                    setActions(next);
                  }}
                >
                  {initial && !actionOptions.some((option) => option.type === a.type) ? (
                    <option value={a.type}>{a.type} (not available)</option>
                  ) : null}
                  {actionOptions.map((option) => (
                    <option key={option.type} value={option.type}>{option.type}</option>
                  ))}
                </Select>
                {a.type === "create_task" ? (
                  <CreateTaskFields
                    label={`Action ${i + 1}: new card`}
                    describedBy={problem ? problemId : undefined}
                    value={a.config}
                    onChange={(config) => setActions(actions.map((other, idx) => (idx === i ? { ...other, config } : other)))}
                  />
                ) : a.type === "assign_user" ? (
                  <AssignFields
                    label={`Action ${i + 1}: assignee`}
                    describedBy={problem ? problemId : undefined}
                    value={a.config}
                    onChange={(config) => setActions(actions.map((other, idx) => (idx === i ? { ...other, config } : other)))}
                  />
                ) : (
                <Textarea
                  rows={2}
                  aria-label={`Action ${i + 1} config`}
                  aria-describedby={[problem ? problemId : "", fields.length > 0 ? `${errorId}-action-${i}` : ""].join(" ").trim() || undefined}
                  className="w-72 font-mono"
                  placeholder={configExample(fields)}
                  value={a.config}
                  onChange={(e) => {
                    const next = [...actions];
                    next[i] = { ...a, config: e.target.value };
                    setActions(next);
                  }}
                />
                )}
                <button
                  type="button"
                  className="pt-2 inline-flex min-h-6 min-w-6 items-center justify-center text-xs text-red-400 hover:text-red-300"
                  onClick={() => setActions(actions.filter((_, idx) => idx !== i))}
                >
                  remove
                </button>
                {problem ? <Problem id={problemId} text={problem} /> : null}
                {fields.length > 0 && !PICKER_ACTIONS.includes(a.type) ? (
                  <p id={`${errorId}-action-${i}`} className="w-full text-xs text-slate-400">
                    {fields.map((field) => (
                      <span key={field.key} className="mr-3">
                        <span className="font-mono">{field.key}</span>
                        {field.required ? " (required)" : " (optional)"}: {field.description}
                      </span>
                    ))}
                  </p>
                ) : null}
              </div>
              );
            })}
          </div>
          <Button
            size="sm"
            variant="secondary"
            className="mt-2"
            disabled={!catalog}
            onClick={() => setActions([...actions, { type: actionOptions[0]?.type ?? "", config: "" }])}
          >
            + Add action
          </Button>
        </div>
      </div>
            <>
          <Button variant="secondary" onClick={props.onClose}>Cancel</Button>
          <Button onClick={() => void submit()} disabled={busy || !catalog}>{rule ? "Save" : "Create"}</Button>
        </>
</Dialog>
  );
}
