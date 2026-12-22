/**
 * AutomationsPage — automation rules administration.
 *
 * Lists automation rules, toggles enabled (PUT /automations/{id} with the
 * full definition), creates rules (POST /automations) with a trigger type
 * select, a simple conditions builder (field/op/value rows), an actions
 * builder (type select + config JSON) and an execution policy
 * (max_runs_per_hour). Per-rule runs are fetched from
 * GET /automations/{id}/runs.
 *
 * Raw `api` calls: create/update automation — the typed createAutomation /
 * updateAutomation signatures are not part of the shared contract; the raw
 * client is used and responses pass through `unwrap()`. listAutomations and
 * listAutomationRuns use typed helpers.
 */
import { useCallback, useEffect, useState } from "react";
import { Link, useParams } from "react-router-dom";
import { api, listAutomationRuns, listAutomations, replayAutomationRun, retryAutomationRun } from "@/lib/api";
import type { AutomationDef, AutomationRun } from "@/lib/api";
import {
  AutomationRunFilters,
  EMPTY_RUN_FILTERS,
  automationRunQuery,
  canReplay,
  canRetry,
  runLabel,
} from "./automationRuns";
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

// ---------------------------------------------------------------- helpers

const TRIGGER_TYPES = [
  "entity_created", "entity_updated", "entity_archived", "task_assigned",
  "workflow_transition", "due_date_approaching", "due_date_exceeded",
  "wip_limit_exceeded", "agent_execution_started", "agent_execution_completed",
  "agent_execution_failed", "scheduled", "webhook_received", "task_stale",
] as const;

const CONDITION_TYPES = ["field", "tag_present", "assignee_is", "state_in"] as const;

const CONDITION_OPS = [
  "equals", "not_equals", "greater_than", "less_than", "contains", "empty", "not_empty", "in",
] as const;

const ACTION_TYPES = [
  "update_entity", "change_status", "assign_user", "assign_agent", "add_tag", "remove_tag",
  "create_task", "create_comment", "send_notification", "trigger_webhook",
  "start_agent_execution", "request_approval", "move_entity",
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

function errText(e: unknown): string {
  if (e instanceof Error) return e.message;
  if (e && typeof e === "object" && "message" in e) return String((e as { message: unknown }).message);
  return String(e);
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

function asAutomation(v: unknown): AutomationLocal | null {
  const a = (v ?? {}) as Record<string, unknown>;
  if (!a.id) return null;
  const trigger = (a.trigger ?? {}) as Record<string, unknown>;
  const policy = (a.execution_policy ?? {}) as Record<string, unknown>;
  const conds = Array.isArray(a.conditions) ? a.conditions : [];
  const acts = Array.isArray(a.actions) ? a.actions : [];
  return {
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
        value: c.value === undefined ? "" : jsonOrEmpty(c.value),
      };
    }),
    actions: acts.map((raw) => {
      const c = (raw ?? {}) as Record<string, unknown>;
      return { type: String(c.type ?? ""), config: jsonOrEmpty(c.config) };
    }),
    max_runs_per_hour: typeof policy.max_runs_per_hour === "number" ? policy.max_runs_per_hour : null,
    created_at: a.created_at ? String(a.created_at) : undefined,
  };
}

function toAutomationLocal(def: AutomationDef): AutomationLocal {
  return asAutomation(def as unknown) ?? {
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
  };
}

function Banner({ kind, text }: { kind: "error" | "notice"; text: string }) {
  return (
    <div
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
  const [runsFor, setRunsFor] = useState<string | null>(null);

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

  const buildBody = (a: AutomationLocal) => {
    const conditions = a.conditions
      .filter((c) => c.type)
      .map((c) => {
        const base: Record<string, unknown> = { type: c.type };
        if (c.field) base.field = c.field;
        if (c.op) base.op = c.op;
        if (c.value.trim() && c.op !== "empty" && c.op !== "not_empty") {
          try {
            base.value = JSON.parse(c.value);
          } catch {
            base.value = c.value;
          }
        }
        return base;
      });
    const actions = a.actions
      .filter((x) => x.type)
      .map((x) => {
        const entry: Record<string, unknown> = { type: x.type };
        if (x.config.trim()) {
          try {
            entry.config = JSON.parse(x.config);
          } catch {
            entry.config = x.config;
          }
        }
        return entry;
      });
    let triggerConfig: unknown = undefined;
    if (a.trigger_config.trim()) {
      try {
        triggerConfig = JSON.parse(a.trigger_config);
      } catch {
        triggerConfig = a.trigger_config;
      }
    }
    return {
      key: a.key,
      name: a.name,
      description: a.description,
      enabled: a.enabled,
      trigger: { type: a.trigger_type, ...(triggerConfig !== undefined ? { config: triggerConfig } : {}) },
      conditions,
      actions,
      execution_policy: a.max_runs_per_hour ? { max_runs_per_hour: a.max_runs_per_hour } : {},
    };
  };

  const toggleEnabled = async (a: AutomationLocal) => {
    setBusy(true);
    setError(null);
    try {
      await api.put(`/automations/${a.id}`, buildBody({ ...a, enabled: !a.enabled }));
      setNotice(`Rule "${a.name}" ${a.enabled ? "disabled" : "enabled"}.`);
      await loadList();
    } catch (e) {
      setError(errText(e));
    } finally {
      setBusy(false);
    }
  };

  return (
    <div className="space-y-4 px-4 py-6 md:px-6">
      <div className="flex flex-wrap items-center gap-3 border-b border-slate-800 pb-2">
        <h1 className="text-sm font-bold uppercase tracking-[0.12em] text-slate-200">Automations</h1>
        <div className="ml-auto flex gap-2">
          <Button variant="secondary" onClick={() => setShowCreate(true)}>New rule</Button>
          <Button variant="ghost" onClick={() => void loadList()}>Reload</Button>
        </div>
      </div>

      {error ? <Banner kind="error" text={error} /> : null}
      {notice ? <Banner kind="notice" text={notice} /> : null}

      <div className="grid grid-cols-1 gap-4 lg:grid-cols-[minmax(280px,1fr)_3fr]">
        <Card className="p-3">
          <h2 className="mb-2 text-xs font-semibold uppercase tracking-wide text-slate-400">
            Rules ({automations.length})
          </h2>
          {loading ? (
            <div className="flex items-center gap-2 p-2 text-sm text-slate-400">
              <Spinner /> Loading...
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
                      <span className="truncate text-sm text-slate-200">{a.name}</span>
                      <Badge
                        className={
                          "ml-auto shrink-0 " +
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

        <div className="space-y-4">
          {selected ? (
            <Card className="p-4">
              <div className="mb-3 flex flex-wrap items-center gap-2">
                <h2 className="text-base font-semibold text-slate-100">{selected.name}</h2>
                <Badge className="font-mono">{selected.key}</Badge>
                <Badge>{selected.trigger_type}</Badge>
                <span className="ml-auto flex gap-2">
                  <Button size="sm" variant={selected.enabled ? "danger" : "secondary"} onClick={() => void toggleEnabled(selected)} disabled={busy}>
                    {selected.enabled ? "Disable" : "Enable"}
                  </Button>
                  <Button size="sm" variant="secondary" onClick={() => setRunsFor(runsFor === selected.id ? null : selected.id)}>
                    {runsFor === selected.id ? "Hide runs" : "View runs"}
                  </Button>
                </span>
              </div>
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
                </div>
                <div className="rounded border border-slate-800 bg-slate-900/50 p-3">
                  <h3 className="mb-1 text-xs font-semibold uppercase tracking-wide text-slate-400">Policy</h3>
                  <p className="text-sm text-slate-300">
                    Max runs per hour: {selected.max_runs_per_hour ?? "unlimited"}
                  </p>
                  {selected.created_at ? (
                    <p className="mt-1 text-xs text-slate-500">
                      Created {selected.created_at.slice(0, 19).replace("T", " ")}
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

          {runsFor && selected ? <RunsCard key={runsFor} automationId={runsFor} name={selected.name} /> : null}
        </div>
      </div>

      {showCreate ? (
        <CreateAutomationDialog
          onClose={() => setShowCreate(false)}
          onCreated={async (msg) => {
            setShowCreate(false);
            setNotice(msg);
            await loadList();
          }}
        />
      ) : null}
    </div>
  );
}

// ---------------------------------------------------------------- runs

function RunsCard(props: { automationId: string; name: string }) {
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
    value ? String(value).slice(0, 19).replace("T", " ") : "-";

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
          <Spinner /> Loading runs...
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
                <tr key={r.id} className="border-b border-slate-900 align-top">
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
                    {(r.actions_run ?? 0)}/{attempted}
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
                      {canRetry(r) ? (
                        <Button
                          size="sm"
                          variant="secondary"
                          disabled={busyRunId !== null}
                          onClick={() => void retryRun(r)}
                        >
                          Retry failed
                        </Button>
                      ) : null}
                      {canReplay(r) ? (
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
                          Confirm replay ({replayPreview.actions})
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
                  </td>
                </tr>
              );
            })}
          </tbody>
        </table>
      )}

      <div className="mt-2 flex items-center gap-2 text-xs text-slate-500">
        <span>
          {total === 0 ? 0 : page * pageSize + 1}-{Math.min(total, (page + 1) * pageSize)} of {total}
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

// ---------------------------------------------------------------- create

function CreateAutomationDialog(props: {
  onClose: () => void;
  onCreated: (msg: string) => void | Promise<void>;
}) {
  const [key, setKey] = useState("");
  const [name, setName] = useState("");
  const [description, setDescription] = useState("");
  const [triggerType, setTriggerType] = useState<string>("task_assigned");
  const [triggerConfig, setTriggerConfig] = useState("");
  const [conditions, setConditions] = useState<ConditionRow[]>([
    { type: "field", field: "", op: "equals", value: "" },
  ]);
  const [actions, setActions] = useState<ActionRow[]>([{ type: "send_notification", config: "" }]);
  const [maxRuns, setMaxRuns] = useState("");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);

  const submit = async () => {
    if (!key.trim() || !name.trim() || !triggerType) {
      setError("Key, name and trigger type are required.");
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
      const body: Record<string, unknown> = {
        key: key.trim(),
        name: name.trim(),
        description: description.trim(),
        enabled: true,
        trigger: { type: triggerType, ...(tConfig !== undefined ? { config: tConfig } : {}) },
        conditions: conditions
          .filter((c) => c.type)
          .map((c) => {
            const base: Record<string, unknown> = { type: c.type };
            if (c.field) base.field = c.field;
            if (c.op) base.op = c.op;
            if (c.value.trim() && c.op !== "empty" && c.op !== "not_empty") {
              try {
                base.value = JSON.parse(c.value);
              } catch {
                base.value = c.value;
              }
            }
            return base;
          }),
        actions: actions
          .filter((a) => a.type)
          .map((a) => {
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
        execution_policy: maxRuns ? { max_runs_per_hour: Number(maxRuns) } : {},
      };
      await api.post("/automations", body);
      await props.onCreated(`Automation "${name.trim()}" created and enabled.`);
    } catch (e) {
      setError(errText(e));
    } finally {
      setBusy(false);
    }
  };

  return (
    <Dialog
      open
      onClose={props.onClose}
      title="New automation rule"
    >
      <div className="space-y-3">
        {error ? <Banner kind="error" text={error} /> : null}
        <div className="grid grid-cols-2 gap-3">
          <Field label="Key (stable identifier)">
            <Input value={key} onChange={(e) => setKey(e.target.value)} placeholder="stale_bug_escalation" />
          </Field>
          <Field label="Name">
            <Input value={name} onChange={(e) => setName(e.target.value)} />
          </Field>
        </div>
        <Field label="Description">
          <Textarea rows={2} value={description} onChange={(e) => setDescription(e.target.value)} />
        </Field>
        <div className="grid grid-cols-2 gap-3">
          <Field label="Trigger type">
            <Select value={triggerType} onChange={(e) => setTriggerType(e.target.value)}>
              {TRIGGER_TYPES.map((t) => (
                <option key={t} value={t}>{t}</option>
              ))}
            </Select>
          </Field>
          <Field label="Max runs per hour (optional)">
            <Input type="number" min={1} value={maxRuns} onChange={(e) => setMaxRuns(e.target.value)} />
          </Field>
        </div>
        <Field label="Trigger config (JSON, optional)">
          <Textarea rows={2} className="font-mono" value={triggerConfig} onChange={(e) => setTriggerConfig(e.target.value)} />
        </Field>

        <div>
          <h3 className="mb-1 text-xs font-semibold uppercase tracking-wide text-slate-400">Conditions</h3>
          <div className="space-y-2">
            {conditions.map((c, i) => (
              <div key={i} className="flex flex-wrap items-center gap-2">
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
                <button
                  type="button"
                  className="text-xs text-red-400 hover:text-red-300"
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
          <div className="space-y-2">
            {actions.map((a, i) => (
              <div key={i} className="flex flex-wrap items-start gap-2">
                <Select
                  className="w-52"
                  value={a.type}
                  onChange={(e) => {
                    const next = [...actions];
                    next[i] = { ...a, type: e.target.value };
                    setActions(next);
                  }}
                >
                  {ACTION_TYPES.map((t) => (
                    <option key={t} value={t}>{t}</option>
                  ))}
                </Select>
                <Textarea
                  rows={2}
                  className="w-72 font-mono"
                  placeholder='{"state": "in_review"}'
                  value={a.config}
                  onChange={(e) => {
                    const next = [...actions];
                    next[i] = { ...a, config: e.target.value };
                    setActions(next);
                  }}
                />
                <button
                  type="button"
                  className="pt-2 text-xs text-red-400 hover:text-red-300"
                  onClick={() => setActions(actions.filter((_, idx) => idx !== i))}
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
            onClick={() => setActions([...actions, { type: "create_comment", config: "" }])}
          >
            + Add action
          </Button>
        </div>
      </div>
            <>
          <Button variant="secondary" onClick={props.onClose}>Cancel</Button>
          <Button onClick={submit} disabled={busy}>Create</Button>
        </>
</Dialog>
  );
}
