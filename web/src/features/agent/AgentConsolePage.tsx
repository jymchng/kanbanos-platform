/**
 * AgentConsolePage — operations console for the CURRENT identity (human or
 * agent identity; the /agent/* endpoints authorize from the token).
 *
 * Sections:
 *  - My profile: GET /agent/me (profile + memberships; hidden if the
 *    identity has no agent profile, e.g. plain humans).
 *  - Discover work: GET /agent/tasks with a workspace selector; claim with
 *    POST /agent/tasks/{id}/claim passing the displayed task version.
 *  - My executions: GET /agent/executions?agent_id={me}; detail Drawer with
 *    logs and actions to add progress / complete / fail the execution.
 *  - Delegated task actions: transitions from GET /agent/tasks/{id}/transitions
 *    executed via POST /tasks/{id}/transitions, plus task completion via
 *    POST /agent/tasks/{id}/complete.
 *  - MCP connection info card (static, no secrets).
 *
 * All /agent/* endpoints use the raw `api` client (the agent API is identity-
 * scoped, so there are no typed helpers); responses pass through `unwrap()`
 * to tolerate payload-or-envelope client shapes.
 */
import { useCallback, useEffect, useMemo, useState } from "react";
import { Link } from "react-router-dom";
import { api, getMe, listWorkspaces } from "@/lib/api";
import type { AgentExecution, Identity, Task } from "@/lib/api";
import {
  Badge,
  Button,
  Card,
  Drawer,
  EmptyState,
  Input,
  Select,
  Spinner,
  Textarea,
} from "@/components/ui";

// ---------------------------------------------------------------- helpers

interface Workspace {
  id: string;
  name: string;
  slug: string;
}

interface AgentMe {
  profile: Record<string, unknown> | null;
  memberships: Array<Record<string, unknown>>;
}

interface ClaimResult {
  task: Task;
  execution: AgentExecution;
}

interface TransitionLite {
  key: string;
  label: string;
  to: string;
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

function shortId(id: string): string {
  return id.length > 8 ? id.slice(0, 8) : id;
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

function executionBadge(status: string): string {
  switch (status) {
    case "running": return "border-indigo-700 text-indigo-300";
    case "completed": return "border-emerald-700 text-emerald-300";
    case "failed": return "border-red-800 text-red-300";
    default: return "";
  }
}

// ---------------------------------------------------------------- page

export default function AgentConsolePage() {
  const [identity, setIdentity] = useState<Identity | null>(null);
  const [profile, setProfile] = useState<Record<string, unknown> | null>(null);
  const [workspaces, setWorkspaces] = useState<Workspace[]>([]);
  const [workspaceId, setWorkspaceId] = useState("");
  const [includeAssigned, setIncludeAssigned] = useState(true);
  const [tasks, setTasks] = useState<Task[]>([]);
  const [executions, setExecutions] = useState<AgentExecution[]>([]);
  const [openExec, setOpenExec] = useState<AgentExecution | null>(null);
  const [activeTask, setActiveTask] = useState<Task | null>(null);
  const [transitions, setTransitions] = useState<TransitionLite[]>([]);
  const [loading, setLoading] = useState(true);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [notice, setNotice] = useState<string | null>(null);

  // Load identity + static references.
  useEffect(() => {
    let alive = true;
    (async () => {
      try {
        const me = unwrap<{ identity: Identity }>((await getMe()) as unknown);
        if (!alive) return;
        setIdentity(me?.identity ?? null);
        try {
          const agentMe = unwrap<AgentMe>(await api.get("/agent/me"));
          if (alive) setProfile(agentMe?.profile ?? null);
        } catch {
          if (alive) setProfile(null); // identity without an agent profile
        }
        const ws = unwrap<Workspace[]>((await listWorkspaces()) as unknown) ?? [];
        if (!alive) return;
        setWorkspaces(ws);
        if (ws.length > 0) setWorkspaceId(ws[0].id);
      } catch (e) {
        if (alive) setError(errText(e));
        if (alive) setLoading(false);
      }
    })();
    return () => {
      alive = false;
    };
  }, []);

  const loadWork = useCallback(async () => {
    if (!workspaceId || !identity) return;
    setLoading(true);
    setError(null);
    try {
      // /agent/tasks requires an agent profile; a human identity without one
      // still gets its (empty) execution list instead of a 404 banner.
      const [t, x] = await Promise.all([
        profile
          ? api.get(
              `/agent/tasks?workspace_id=${encodeURIComponent(workspaceId)}&include_assigned=${includeAssigned}`,
            )
          : Promise.resolve(null),
        api.get(`/agent/executions?agent_id=${encodeURIComponent(identity.id)}&limit=50`),
      ]);
      const taskList = t ? unwrap<Task[]>(t) ?? [] : [];
      const execList = unwrap<AgentExecution[]>(x) ?? [];
      setTasks(taskList);
      setExecutions(execList);
      const mine = taskList.find(
        (tk) => Array.isArray(tk.assignee_ids) && tk.assignee_ids.includes(identity.id),
      );
      setActiveTask((cur) => {
        if (cur && taskList.some((tk) => tk.id === cur.id)) return taskList.find((tk) => tk.id === cur.id) ?? cur;
        return mine ?? null;
      });
    } catch (e) {
      setError(errText(e));
    } finally {
      setLoading(false);
    }
  }, [workspaceId, includeAssigned, identity, profile]);

  useEffect(() => {
    void loadWork();
  }, [loadWork]);

  // Transitions for the active (claimed/delegated) task.
  useEffect(() => {
    if (!activeTask) {
      setTransitions([]);
      return;
    }
    let alive = true;
    (async () => {
      try {
        const raw = unwrap<unknown>(await api.get(`/agent/tasks/${activeTask.id}/transitions`));
        const list = Array.isArray(raw)
          ? raw
          : Array.isArray((raw as { transitions?: unknown[] })?.transitions)
            ? ((raw as { transitions: unknown[] }).transitions)
            : [];
        const mapped = (list as Array<Record<string, unknown>>).map((t) => ({
          key: String(t.key ?? ""),
          label: String(t.label ?? t.key ?? ""),
          to: String(t.to ?? ""),
        }));
        if (alive) setTransitions(mapped.filter((t) => t.key));
      } catch {
        if (alive) setTransitions([]);
      }
    })();
    return () => {
      alive = false;
    };
  }, [activeTask]);

  const claim = async (task: Task) => {
    setBusy(true);
    setError(null);
    try {
      const res = unwrap<ClaimResult>(
        await api.post(`/agent/tasks/${task.id}/claim`, { expected_version: task.version }),
      );
      setNotice(
        `Claimed "${res.task.title}" (execution ${shortId(res.execution.id)}). Add progress from the executions table.`,
      );
      setActiveTask(res.task);
      await loadWork();
    } catch (e) {
      setError(errText(e));
    } finally {
      setBusy(false);
    }
  };

  const completeTask = async () => {
    if (!activeTask) return;
    setBusy(true);
    setError(null);
    try {
      await api.post(`/agent/tasks/${activeTask.id}/complete`, { note: "Completed from agent console" });
      setNotice(`Task "${activeTask.title}" completed.`);
      setActiveTask(null);
      await loadWork();
    } catch (e) {
      setError(errText(e));
    } finally {
      setBusy(false);
    }
  };

  const runTransition = async (t: TransitionLite) => {
    if (!activeTask) return;
    setBusy(true);
    setError(null);
    try {
      await api.post(`/tasks/${activeTask.id}/transitions`, {
        transition_key: t.key,
        note: "Transitioned from agent console",
      });
      setNotice(`Task moved via "${t.key}".`);
      await loadWork();
    } catch (e) {
      setError(errText(e));
    } finally {
      setBusy(false);
    }
  };

  const capabilityList = useMemo(() => {
    const caps = profile?.capabilities;
    return Array.isArray(caps) ? caps.map(String) : [];
  }, [profile]);

  if (loading && !identity) {
    return (
      <div className="flex items-center gap-2 p-6 text-sm text-slate-400">
        <Spinner /> Loading console...
      </div>
    );
  }

  return (
    <div className="space-y-4 px-4 py-6 md:px-6">
      <div className="flex flex-wrap items-center gap-3 border-b border-slate-800 pb-2">
        <h1 className="text-sm font-bold uppercase tracking-[0.12em] text-slate-200">Agent Console</h1>
        {identity ? (
          <span className="text-sm text-slate-400">
            Signed in as <span className="text-slate-200">{identity.display_name || identity.username}</span>
            <Badge className="ml-2">{identity.type}</Badge>
          </span>
        ) : null}
        <div className="ml-auto flex items-center gap-2">
          <Link to="/agents/events" className="text-sm text-indigo-400 hover:text-indigo-300">
            Event stream
          </Link>
          <span className="text-sm text-slate-400">Workspace</span>
          <Select className="w-52" value={workspaceId} onChange={(e) => setWorkspaceId(e.target.value)}>
            {workspaces.map((w) => (
              <option key={w.id} value={w.id}>{w.name}</option>
            ))}
          </Select>
          <label className="flex items-center gap-1.5 text-sm text-slate-300">
            <input type="checkbox" checked={includeAssigned} onChange={(e) => setIncludeAssigned(e.target.checked)} />
            include assigned
          </label>
          <Button variant="ghost" onClick={() => void loadWork()}>Refresh</Button>
        </div>
      </div>

      {error ? <Banner kind="error" text={error} /> : null}
      {notice ? <Banner kind="notice" text={notice} /> : null}

      {profile ? (
        <Card className="p-4">
          <h2 className="mb-2 text-sm font-semibold text-slate-100">My agent profile</h2>
          <div className="grid grid-cols-2 gap-3 text-sm md:grid-cols-4">
            <Fact label="Provider" value={String(profile.provider ?? "-")} />
            <Fact label="Model" value={String(profile.model ?? "-")} />
            <Fact label="Runtime" value={String(profile.runtime ?? "-")} />
            <Fact label="Status" value={String(profile.status ?? "-")} />
            <Fact label="Active tasks" value={String(profile.active_tasks ?? 0)} />
            <Fact label="Max concurrent tasks" value={String(profile.max_concurrent_tasks ?? 0)} />
          </div>
          {capabilityList.length > 0 ? (
            <div className="mt-2 flex flex-wrap gap-1">
              {capabilityList.map((c) => (
                <Badge key={c}>{c}</Badge>
              ))}
            </div>
          ) : null}
        </Card>
      ) : null}

      <div className="grid grid-cols-1 gap-4 xl:grid-cols-2">
        {/* discover work */}
        <Card className="p-4">
          <h2 className="mb-2 text-sm font-semibold text-slate-100">
            Discover work ({tasks.length})
          </h2>
          {loading ? (
            <div className="flex items-center gap-2 p-2 text-sm text-slate-400">
              <Spinner /> Loading tasks...
            </div>
          ) : tasks.length === 0 ? (
            <EmptyState
              title="No discoverable work"
              description={
                profile
                  ? "No tasks match your capabilities in this workspace, or none are unassigned."
                  : "This console acts as an agent identity; your account has no agent profile."
              }
            />
          ) : (
            <table className="w-full text-sm">
              <thead>
                <tr className="border-b border-slate-800 text-left text-xs uppercase tracking-wide text-slate-500">
                  <th className="py-1 pr-2 font-medium">#</th>
                  <th className="py-1 pr-2 font-medium">Title</th>
                  <th className="py-1 pr-2 font-medium">Type</th>
                  <th className="py-1 pr-2 font-medium">State</th>
                  <th className="py-1 pr-2 font-medium">Ver</th>
                  <th className="py-1 font-medium" />
                </tr>
              </thead>
              <tbody>
                {tasks.map((t) => (
                  <tr key={t.id} className="border-b border-slate-900">
                    <td className="py-1.5 pr-2 font-mono text-xs text-slate-400">{t.number}</td>
                    <td className="max-w-[220px] truncate py-1.5 pr-2 text-slate-200">{t.title}</td>
                    <td className="py-1.5 pr-2 text-slate-400">{t.type_key}</td>
                    <td className="py-1.5 pr-2 text-slate-400">{t.state_key}</td>
                    <td className="py-1.5 pr-2 font-mono text-xs text-slate-500">v{t.version}</td>
                    <td className="py-1.5 text-right">
                      <Button size="sm" onClick={() => void claim(t)} disabled={busy}>
                        Claim
                      </Button>
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          )}
        </Card>

        <div className="space-y-4">
          {/* active task actions */}
          <Card className="p-4">
            <h2 className="mb-2 text-sm font-semibold text-slate-100">Delegated task actions</h2>
            {activeTask ? (
              <div className="space-y-2">
                <div className="flex flex-wrap items-center gap-2 text-sm">
                  <span className="font-mono text-xs text-slate-500">#{activeTask.number}</span>
                  <span className="text-slate-200">{activeTask.title}</span>
                  <Badge>{activeTask.state_key}</Badge>
                  <Badge className="font-mono">v{activeTask.version}</Badge>
                </div>
                <div className="flex flex-wrap gap-2">
                  {transitions.map((t) => (
                    <Button key={t.key} size="sm" variant="secondary" onClick={() => void runTransition(t)} disabled={busy}>
                      {t.label || t.key}
                    </Button>
                  ))}
                  {transitions.length === 0 ? (
                    <span className="text-sm text-slate-500">No transitions available from the current state.</span>
                  ) : null}
                  <Button size="sm" onClick={completeTask} disabled={busy}>Complete task</Button>
                </div>
              </div>
            ) : (
              <p className="text-sm text-slate-500">
                No claimed task selected. Claim work on the left to enable transitions and completion.
              </p>
            )}
          </Card>

          {/* executions */}
          <Card className="p-4">
            <h2 className="mb-2 text-sm font-semibold text-slate-100">
              My executions ({executions.length})
            </h2>
            {executions.length === 0 ? (
              <p className="text-sm text-slate-500">No executions recorded yet.</p>
            ) : (
              <table className="w-full text-sm">
                <thead>
                  <tr className="border-b border-slate-800 text-left text-xs uppercase tracking-wide text-slate-500">
                    <th className="py-1 pr-2 font-medium">Execution</th>
                    <th className="py-1 pr-2 font-medium">Task</th>
                    <th className="py-1 pr-2 font-medium">Status</th>
                    <th className="py-1 pr-2 font-medium">Started</th>
                    <th className="py-1 font-medium" />
                  </tr>
                </thead>
                <tbody>
                  {executions.map((x) => (
                    <tr key={x.id} className="border-b border-slate-900">
                      <td className="py-1.5 pr-2 font-mono text-xs text-slate-400">{shortId(x.id)}</td>
                      <td className="py-1.5 pr-2 font-mono text-xs text-slate-400">{shortId(x.task_id)}</td>
                      <td className="py-1.5 pr-2">
                        <Badge className={executionBadge(x.status)}>{x.status}</Badge>
                      </td>
                      <td className="py-1.5 pr-2 text-xs text-slate-500">
                        {x.started_at ? String(x.started_at).slice(0, 19).replace("T", " ") : "-"}
                      </td>
                      <td className="py-1.5 text-right">
                        <Button size="sm" variant="ghost" onClick={() => setOpenExec(x)}>Detail</Button>
                      </td>
                    </tr>
                  ))}
                </tbody>
              </table>
            )}
          </Card>
        </div>
      </div>

      <McpCard />

      {openExec ? (
        <ExecutionDrawer
          execution={openExec}
          onClose={() => setOpenExec(null)}
          onChanged={async (msg) => {
            setOpenExec(null);
            setNotice(msg);
            await loadWork();
          }}
        />
      ) : null}
    </div>
  );
}

function Fact(props: { label: string; value: string }) {
  return (
    <div className="rounded border border-slate-800 bg-slate-900/50 p-2">
      <div className="text-xs text-slate-500">{props.label}</div>
      <div className="truncate text-slate-200">{props.value}</div>
    </div>
  );
}

// ---------------------------------------------------------------- mcp card

function McpCard() {
  return (
    <Card className="p-4">
      <h2 className="mb-2 text-sm font-semibold text-slate-100">MCP connection</h2>
      <div className="grid grid-cols-1 gap-3 md:grid-cols-2">
        <div className="rounded border border-slate-800 bg-slate-950 p-3">
          <h3 className="mb-1 text-xs font-semibold uppercase tracking-wide text-slate-400">stdio</h3>
          <pre className="overflow-auto font-mono text-xs text-slate-300">
{`# token comes from KANBANOS_TOKEN or -token flag
KANBANOS_TOKEN=<agent-token> mcp-stdio`}
          </pre>
          <p className="mt-1 text-xs text-slate-500">
            JSON-RPC 2.0, protocolVersion 2024-11-05, 34 tools.
          </p>
        </div>
        <div className="rounded border border-slate-800 bg-slate-950 p-3">
          <h3 className="mb-1 text-xs font-semibold uppercase tracking-wide text-slate-400">Streamable HTTP</h3>
          <pre className="overflow-auto font-mono text-xs text-slate-300">
{`POST /mcp
Authorization: Bearer <agent-token>`}
          </pre>
          <p className="mt-1 text-xs text-slate-500">
            Bearer auth uses an agent token or API key; every tool call is audit-logged.
          </p>
        </div>
      </div>
    </Card>
  );
}

// ---------------------------------------------------------------- execution drawer

function ExecutionDrawer(props: {
  execution: AgentExecution;
  onClose: () => void;
  onChanged: (msg: string) => void | Promise<void>;
}) {
  const { execution: x } = props;
  const [log, setLog] = useState("");
  const [outputRefs, setOutputRefs] = useState("");
  const [errorText, setErrorText] = useState("");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);

  const act = async (fn: () => Promise<void>) => {
    setBusy(true);
    setError(null);
    try {
      await fn();
    } catch (e) {
      setError(errText(e));
    } finally {
      setBusy(false);
    }
  };

  const addProgress = () =>
    act(async () => {
      if (!log.trim()) {
        setError("Progress log text is required.");
        return;
      }
      await api.post(`/agent/executions/${x.id}/progress`, { log: log.trim() });
      await props.onChanged("Progress added.");
    });

  const complete = () =>
    act(async () => {
      let refs: string[] = [];
      if (outputRefs.trim()) {
        const parsed: unknown = JSON.parse(outputRefs);
        if (!Array.isArray(parsed)) throw new Error("output_refs must be a JSON array of strings.");
        refs = parsed.map(String);
      }
      await api.post(`/agent/executions/${x.id}/complete`, {
        ...(refs.length > 0 ? { output_refs: refs } : {}),
      });
      await props.onChanged("Execution completed.");
    });

  const fail = () =>
    act(async () => {
      if (!errorText.trim()) {
        setError("An error description is required to fail an execution.");
        return;
      }
      await api.post(`/agent/executions/${x.id}/fail`, { error: errorText.trim() });
      await props.onChanged("Execution marked failed.");
    });

  const logs = Array.isArray(x.logs) ? x.logs : [];

  return (
    <Drawer open onClose={props.onClose} title={`Execution ${shortId(x.id)}`}>
      <div className="space-y-4">
        {error ? <Banner kind="error" text={error} /> : null}
        <div className="flex flex-wrap items-center gap-2 text-sm">
          <Badge className={executionBadge(x.status)}>{x.status}</Badge>
          <span className="font-mono text-xs text-slate-500">task {shortId(x.task_id)}</span>
          {x.started_at ? (
            <span className="text-xs text-slate-500">
              started {String(x.started_at).slice(0, 19).replace("T", " ")}
            </span>
          ) : null}
          {x.finished_at ? (
            <span className="text-xs text-slate-500">
              finished {String(x.finished_at).slice(0, 19).replace("T", " ")}
            </span>
          ) : null}
        </div>

        <section>
          <h3 className="mb-1 text-xs font-semibold uppercase tracking-wide text-slate-400">Logs</h3>
          {logs.length === 0 ? (
            <p className="text-sm text-slate-500">No progress logs yet.</p>
          ) : (
            <ul className="max-h-56 space-y-1 overflow-auto rounded border border-slate-800 bg-slate-950 p-2">
              {logs.map((l, i) => (
                <li key={i} className="font-mono text-xs text-slate-300">
                  {typeof l === "string" ? l : JSON.stringify(l)}
                </li>
              ))}
            </ul>
          )}
        </section>

        <section className="space-y-2">
          <h3 className="text-xs font-semibold uppercase tracking-wide text-slate-400">Actions</h3>
          <Textarea
            rows={2}
            placeholder="Add progress log..."
            value={log}
            onChange={(e) => setLog(e.target.value)}
          />
          <Button size="sm" onClick={addProgress} disabled={busy}>Add progress</Button>

          <Textarea
            rows={2}
            className="font-mono"
            placeholder='output_refs JSON array, e.g. ["pr://42"]'
            value={outputRefs}
            onChange={(e) => setOutputRefs(e.target.value)}
          />
          <Button size="sm" onClick={complete} disabled={busy}>Complete execution</Button>

          <Input
            placeholder="Error description (to fail)"
            value={errorText}
            onChange={(e) => setErrorText(e.target.value)}
          />
          <Button size="sm" variant="danger" onClick={fail} disabled={busy}>Fail execution</Button>
        </section>
      </div>
    </Drawer>
  );
}
