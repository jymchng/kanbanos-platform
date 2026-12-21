/**
 * BoardDesignerPage — board configuration editor.
 *
 * Lists boards per workspace (typed listBoards), loads the full definition
 * via the board snapshot endpoint (getBoardSnapshot -> definition), edits
 * name/key/workflow/task types/columns (key, label, state keys projected
 * from the selected workflow, WIP limit, color), swimlane mode, WIP
 * behavior and default view. Create uses POST /boards and update uses
 * PUT /boards/{id} through a local rawCall() (the scaffold client has no
 * typed helpers for board writes and no generic `api` export). A live
 * preview strip renders each column with its color.
 */
import { useCallback, useEffect, useMemo, useState } from "react";
import { useParams } from "react-router-dom";
import {
  getBoardSnapshot,
  getToken,
  listBoards,
  listTaskTypes,
  listWorkflows,
  listWorkspaces,
} from "@/lib/api";
import type { BoardDefinition, WorkflowDefinition } from "@/lib/api";
import { Badge } from "@/components/ui/Badge";
import { Button } from "@/components/ui/Button";
import { Card } from "@/components/ui/Card";
import { Dialog } from "@/components/ui/Dialog";
import { EmptyState } from "@/components/ui/EmptyState";
import { Input } from "@/components/ui/Input";
import { Select } from "@/components/ui/Select";
import { Spinner } from "@/components/ui/Spinner";

// ---------------------------------------------------------------- helpers

interface BoardColumn {
  key: string;
  label: string;
  state_keys: string[];
  position: number;
  wip_limit?: number | null;
  color?: string;
}

interface BoardDef {
  id: string;
  workspace_id: string;
  key: string;
  name: string;
  description?: string;
  workflow_key: string;
  task_types: string[];
  columns: BoardColumn[];
  swimlanes_mode: string;
  wip_behavior: string;
  default_view: string;
}

interface WfStateLite {
  key: string;
  label: string;
  color?: string;
}

const SWIMLANE_MODES = ["none", "assignee", "agent", "task_type", "tag", "parent", "custom_field", "state"];
const WIP_BEHAVIORS = ["warn", "block", "require_justification"];
const VIEW_TYPES = ["kanban", "table", "list", "calendar"];

const COLUMN_PALETTE = ["#8e2a22", "#2c5677", "#3d6b4f", "#a8731f", "#a33226", "#5b3a6b", "#2f5d5a"];

/** Raw REST call mirroring the scaffold client conventions (see file header). */
async function rawCall<T>(method: string, path: string, body?: unknown): Promise<T> {
  const headers: Record<string, string> = { "Content-Type": "application/json" };
  const token = getToken();
  if (token) headers.Authorization = `Bearer ${token}`;
  const res = await fetch(`/api/v1${path}`, {
    method,
    headers,
    ...(body === undefined ? {} : { body: JSON.stringify(body) }),
  });
  const payload = (await res.json().catch(() => null)) as
    | { data?: T; error?: { message?: string } }
    | null;
  if (!res.ok) throw new Error(payload?.error?.message ?? `Request failed (${res.status})`);
  return (payload !== null && payload.data !== undefined ? payload.data : payload) as T;
}

function errText(e: unknown): string {
  if (e instanceof Error) return e.message;
  if (e && typeof e === "object" && "message" in e) return String((e as { message: unknown }).message);
  return String(e);
}

function asBoard(b: BoardDefinition | undefined | null): BoardDef | null {
  if (!b || !b.id) return null;
  return {
    id: b.id,
    workspace_id: b.workspace_id,
    key: b.key,
    name: b.name,
    description: b.description,
    workflow_key: b.workflow_key,
    task_types: b.task_types ?? [],
    columns: (b.columns ?? []).map((c, i) => ({
      key: c.key,
      label: c.label,
      state_keys: c.state_keys ?? [],
      position: c.position ?? i,
      wip_limit: c.wip_limit ?? null,
      color: c.color,
    })),
    swimlanes_mode: b.swimlanes?.mode ?? "none",
    wip_behavior: b.wip?.behavior ?? "warn",
    default_view: b.default_view ?? "kanban",
  };
}

function workflowStates(wf: WorkflowDefinition): WfStateLite[] {
  return (wf.document?.states ?? []).map((s) => ({
    key: s.key,
    label: s.label,
    color: s.color,
  }));
}

function Banner({ kind, text }: { kind: "error" | "notice"; text: string }) {
  return (
    <div
      className={
        "mb-3 rounded border px-3 py-2 text-sm " +
        (kind === "error"
          ? "border-red-900 bg-red-950/60 text-red-200"
          : "border-emerald-900 bg-emerald-950/60 text-emerald-200")
      }
    >
      {text}
    </div>
  );
}

function Field(props: { label: string; children: React.ReactNode }) {
  return (
    <label className="block text-sm">
      <span className="mb-1 block text-slate-300">{props.label}</span>
      {props.children}
    </label>
  );
}

// ---------------------------------------------------------------- page

export default function BoardDesignerPage() {
  const params = useParams();
  const [workspaces, setWorkspaces] = useState<Array<{ id: string; name: string }>>([]);
  const [workspaceId, setWorkspaceId] = useState(params.workspaceId ?? "");
  const [boards, setBoards] = useState<BoardDefinition[]>([]);
  const [workflows, setWorkflows] = useState<WorkflowDefinition[]>([]);
  const [taskTypes, setTaskTypes] = useState<Array<{ key: string; name: string }>>([]);
  const [selectedId, setSelectedId] = useState<string | null>(null);
  const [board, setBoard] = useState<BoardDef | null>(null);
  const [savedBoard, setSavedBoard] = useState<BoardDef | null>(null);
  const [loading, setLoading] = useState(true);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [notice, setNotice] = useState<string | null>(null);
  const [showCreate, setShowCreate] = useState(false);

  const dirty = useMemo(
    () => !!board && !!savedBoard && JSON.stringify(board) !== JSON.stringify(savedBoard),
    [board, savedBoard],
  );

  const selectedWf = workflows.find((w) => w.key === board?.workflow_key) ?? null;
  const availableStates = useMemo(
    () => (selectedWf ? workflowStates(selectedWf) : []),
    [selectedWf],
  );

  // Static references.
  useEffect(() => {
    let alive = true;
    (async () => {
      try {
        const [ws, wfs, tts] = await Promise.all([listWorkspaces(), listWorkflows(), listTaskTypes()]);
        if (!alive) return;
        setWorkspaces(ws.items.map((w) => ({ id: w.id, name: w.name })));
        setWorkflows(wfs.items);
        setTaskTypes(tts.items.map((t) => ({ key: t.key, name: t.name })));
        setWorkspaceId((cur) => cur || ws.items[0]?.id || "");
        if (ws.items.length === 0) setLoading(false);
      } catch (e) {
        if (alive) setError(errText(e));
        if (alive) setLoading(false);
      }
    })();
    return () => {
      alive = false;
    };
  }, []);

  const loadBoards = useCallback(async (wsId: string) => {
    if (!wsId) return;
    setLoading(true);
    setError(null);
    try {
      const page = await listBoards(wsId);
      setBoards(page.items);
      setSelectedId((cur) => (cur && page.items.some((b) => b.id === cur) ? cur : page.items[0]?.id ?? null));
    } catch (e) {
      setError(errText(e));
      setBoards([]);
    } finally {
      setLoading(false);
    }
  }, []);

  useEffect(() => {
    if (workspaceId) void loadBoards(workspaceId);
  }, [workspaceId, loadBoards]);

  const loadBoard = useCallback(async (id: string) => {
    setBusy(true);
    setError(null);
    try {
      const snapshot = await getBoardSnapshot(id);
      const full = asBoard(snapshot.definition);
      setBoard(full);
      setSavedBoard(full);
    } catch (e) {
      setError(errText(e));
    } finally {
      setBusy(false);
    }
  }, []);

  useEffect(() => {
    if (selectedId) void loadBoard(selectedId);
  }, [selectedId, loadBoard]);

  const saveBoard = async () => {
    if (!board) return;
    setBusy(true);
    setError(null);
    try {
      await rawCall("PUT", `/boards/${board.id}`, {
        workspace_id: board.workspace_id,
        key: board.key,
        name: board.name,
        description: board.description ?? "",
        workflow_key: board.workflow_key,
        task_types: board.task_types,
        columns: board.columns.map((c, i) => ({
          key: c.key,
          label: c.label,
          state_keys: c.state_keys,
          position: i,
          ...(c.wip_limit ? { wip_limit: c.wip_limit } : {}),
          ...(c.color ? { color: c.color } : {}),
        })),
        swimlanes: { mode: board.swimlanes_mode },
        wip: { behavior: board.wip_behavior },
        default_view: board.default_view,
      });
      setNotice("Board saved.");
      await loadBoard(board.id);
      await loadBoards(workspaceId);
    } catch (e) {
      setError(errText(e));
    } finally {
      setBusy(false);
    }
  };

  const patchColumn = (idx: number, p: Partial<BoardColumn>) => {
    if (!board) return;
    setBoard({ ...board, columns: board.columns.map((c, i) => (i === idx ? { ...c, ...p } : c)) });
  };

  const toggleStateKey = (idx: number, stateKey: string) => {
    if (!board) return;
    const col = board.columns[idx];
    if (!col) return;
    const next = col.state_keys.includes(stateKey)
      ? col.state_keys.filter((k) => k !== stateKey)
      : [...col.state_keys, stateKey];
    patchColumn(idx, { state_keys: next });
  };

  const toggleTaskType = (key: string) => {
    if (!board) return;
    const next = board.task_types.includes(key)
      ? board.task_types.filter((t) => t !== key)
      : [...board.task_types, key];
    setBoard({ ...board, task_types: next });
  };

  return (
    <div className="space-y-4 px-4 py-6 md:px-6">
      <div className="flex flex-wrap items-center gap-3 border-b border-slate-800 pb-2">
        <h1 className="text-sm font-bold uppercase tracking-[0.12em] text-slate-200">Board Designer</h1>
        <div className="ml-auto flex w-full items-center gap-2 sm:w-auto">
          <span className="shrink-0 text-sm text-slate-400">Workspace</span>
          <Select className="min-w-0 flex-1 sm:w-52" value={workspaceId} onChange={(e) => setWorkspaceId(e.target.value)}>
            {workspaces.map((w) => (
              <option key={w.id} value={w.id}>{w.name}</option>
            ))}
          </Select>
          <Button variant="outline" className="shrink-0 whitespace-nowrap" onClick={() => setShowCreate(true)} disabled={!workspaceId}>
            New board
          </Button>
        </div>
      </div>

      {error ? <Banner kind="error" text={error} /> : null}
      {notice ? <Banner kind="notice" text={notice} /> : null}

      <div className="grid grid-cols-1 gap-4 lg:grid-cols-[minmax(240px,1fr)_3fr]">
        <Card className="p-3">
          <h2 className="mb-2 text-xs font-semibold uppercase tracking-wide text-slate-400">
            Boards ({boards.length})
          </h2>
          {loading ? (
            <div className="flex items-center gap-2 p-2 text-sm text-slate-400">
              <Spinner /> Loading...
            </div>
          ) : boards.length === 0 ? (
            <EmptyState title="No boards" description="Create the first board in this workspace." />
          ) : (
            <ul className="space-y-1">
              {boards.map((b) => (
                <li key={b.id}>
                  <button
                    type="button"
                    onClick={() => setSelectedId(b.id)}
                    className={
                      "w-full rounded px-2 py-1.5 text-left " +
                      (b.id === selectedId ? "bg-indigo-950/70 ring-1 ring-indigo-800" : "hover:bg-slate-900")
                    }
                  >
                    <div className="truncate text-sm text-slate-200">{b.name}</div>
                    <div className="font-mono text-xs text-slate-500">{b.key}</div>
                  </button>
                </li>
              ))}
            </ul>
          )}
        </Card>

        <Card className="p-4">
          {!board ? (
            <EmptyState title="Select a board" description="Pick a board on the left, or create a new one." />
          ) : busy && !savedBoard ? (
            <div className="flex items-center gap-2 p-4 text-sm text-slate-400">
              <Spinner /> Loading board...
            </div>
          ) : (
            <div className="space-y-4">
              <div className="flex flex-wrap items-center gap-2">
                <h2 className="text-base font-semibold text-slate-100">{board.name}</h2>
                <Badge className="font-mono normal-case">{board.key}</Badge>
                {dirty ? <Badge variant="amber">unsaved changes</Badge> : null}
                <span className="ml-auto">
                  <Button size="sm" onClick={() => void saveBoard()} disabled={busy}>Save board</Button>
                </span>
              </div>

              <div className="grid grid-cols-1 gap-3 md:grid-cols-4">
                <Field label="Name">
                  <Input value={board.name} onChange={(e) => setBoard({ ...board, name: e.target.value })} />
                </Field>
                <Field label="Key">
                  <Input value={board.key} disabled className="font-mono opacity-70" />
                </Field>
                <Field label="Workflow">
                  <Select
                    value={board.workflow_key}
                    onChange={(e) => setBoard({ ...board, workflow_key: e.target.value })}
                  >
                    {workflows.map((w) => (
                      <option key={w.key} value={w.key}>{w.key}</option>
                    ))}
                  </Select>
                </Field>
                <Field label="Default view">
                  <Select
                    value={board.default_view}
                    onChange={(e) => setBoard({ ...board, default_view: e.target.value })}
                  >
                    {VIEW_TYPES.map((v) => (
                      <option key={v} value={v}>{v}</option>
                    ))}
                  </Select>
                </Field>
              </div>

              <div>
                <h3 className="mb-1 text-xs font-semibold uppercase tracking-wide text-slate-400">
                  Task types
                </h3>
                <div className="flex flex-wrap gap-3">
                  {taskTypes.map((t) => (
                    <label key={t.key} className="flex items-center gap-1.5 text-sm text-slate-300">
                      <input
                        type="checkbox"
                        checked={board.task_types.includes(t.key)}
                        onChange={() => toggleTaskType(t.key)}
                      />
                      {t.name}
                    </label>
                  ))}
                  {taskTypes.length === 0 ? (
                    <span className="text-sm text-slate-500">No task types published yet.</span>
                  ) : null}
                </div>
              </div>

              <div className="grid grid-cols-1 gap-3 md:grid-cols-2">
                <Field label="Swimlanes mode">
                  <Select
                    value={board.swimlanes_mode}
                    onChange={(e) => setBoard({ ...board, swimlanes_mode: e.target.value })}
                  >
                    {SWIMLANE_MODES.map((m) => (
                      <option key={m} value={m}>{m}</option>
                    ))}
                  </Select>
                </Field>
                <Field label="WIP behavior">
                  <Select
                    value={board.wip_behavior}
                    onChange={(e) => setBoard({ ...board, wip_behavior: e.target.value })}
                  >
                    {WIP_BEHAVIORS.map((b) => (
                      <option key={b} value={b}>{b}</option>
                    ))}
                  </Select>
                </Field>
              </div>

              <div>
                <h3 className="mb-1 text-xs font-semibold uppercase tracking-wide text-slate-400">
                  Columns ({board.columns.length})
                </h3>
                {availableStates.length > 0 ? (
                  <p className="mb-2 text-xs text-slate-500">
                    State keys come from workflow "{board.workflow_key}": {availableStates.map((s) => s.key).join(", ")}
                  </p>
                ) : (
                  <p className="mb-2 text-xs text-amber-300">
                    Selected workflow not found among published workflows; state keys are editable as-is.
                  </p>
                )}
                <div className="space-y-2">
                  {board.columns.map((c, i) => (
                    <div key={i} className="rounded border border-slate-800 bg-slate-900/50 p-2">
                      <div className="flex flex-wrap items-end gap-2">
                        <Field label="Key">
                          <Input className="w-32" value={c.key} onChange={(e) => patchColumn(i, { key: e.target.value })} />
                        </Field>
                        <Field label="Label">
                          <Input className="w-36" value={c.label} onChange={(e) => patchColumn(i, { label: e.target.value })} />
                        </Field>
                        <Field label="WIP limit">
                          <Input
                            className="w-20"
                            type="number"
                            min={0}
                            value={c.wip_limit ?? ""}
                            onChange={(e) =>
                              patchColumn(i, { wip_limit: e.target.value === "" ? null : Number(e.target.value) })
                            }
                          />
                        </Field>
                        <Field label="Color">
                          <input
                            type="color"
                            className="h-8 w-12 cursor-pointer rounded border border-slate-700 bg-transparent"
                            value={c.color || "#8e2a22"}
                            onChange={(e) => patchColumn(i, { color: e.target.value })}
                          />
                        </Field>
                        <span className="pb-1">
                          <button
                            type="button"
                            className="text-xs text-red-400 hover:text-red-300"
                            onClick={() =>
                              setBoard({ ...board, columns: board.columns.filter((_, idx) => idx !== i) })
                            }
                          >
                            remove
                          </button>
                        </span>
                      </div>
                      <div className="mt-2 flex flex-wrap gap-2">
                        {availableStates.map((s) => (
                          <label
                            key={s.key}
                            className={
                              "flex cursor-pointer items-center gap-1.5 rounded border px-2 py-0.5 text-xs " +
                              (c.state_keys.includes(s.key)
                                ? "border-indigo-700 bg-indigo-950/60 text-indigo-200"
                                : "border-slate-700 text-slate-400")
                            }
                          >
                            <input
                              type="checkbox"
                              className="hidden"
                              checked={c.state_keys.includes(s.key)}
                              onChange={() => toggleStateKey(i, s.key)}
                            />
                            {s.color ? (
                              <span className="h-2 w-2 rounded-full" style={{ backgroundColor: s.color }} />
                            ) : null}
                            {s.key}
                          </label>
                        ))}
                      </div>
                    </div>
                  ))}
                </div>
                <div className="mt-2 flex gap-2">
                  <Button
                    size="sm"
                    variant="outline"
                    onClick={() =>
                      setBoard({
                        ...board,
                        columns: [
                          ...board.columns,
                          {
                            key: `column_${board.columns.length + 1}`,
                            label: `Column ${board.columns.length + 1}`,
                            state_keys: [],
                            position: board.columns.length,
                            wip_limit: null,
                            color: COLUMN_PALETTE[board.columns.length % COLUMN_PALETTE.length],
                          },
                        ],
                      })
                    }
                  >
                    + Add column
                  </Button>
                </div>
              </div>

              <div>
                <h3 className="mb-2 text-xs font-semibold uppercase tracking-wide text-slate-400">
                  Live preview
                </h3>
                <div className="flex gap-2 overflow-x-auto rounded border border-slate-800 bg-slate-950 p-2">
                  {board.columns.map((c, i) => (
                    <div key={i} className="min-w-[130px] flex-1 rounded border border-slate-800 bg-slate-900/60">
                      <div
                        className="rounded-t px-2 py-1 text-xs font-semibold text-white"
                        style={{ backgroundColor: c.color || "#8e2a22" }}
                      >
                        {c.label}
                      </div>
                      <div className="px-2 py-1.5 text-[11px] text-slate-400">
                        <div className="truncate font-mono">{c.key}</div>
                        <div>states: {c.state_keys.length > 0 ? c.state_keys.join(", ") : "none"}</div>
                        <div>WIP: {c.wip_limit ?? "none"}</div>
                      </div>
                    </div>
                  ))}
                  {board.columns.length === 0 ? (
                    <p className="p-2 text-sm text-slate-500">No columns defined.</p>
                  ) : null}
                </div>
              </div>
            </div>
          )}
        </Card>
      </div>

      {showCreate ? (
        <CreateBoardDialog
          workspaceId={workspaceId}
          workflows={workflows.map((w) => ({ key: w.key, states: workflowStates(w) }))}
          onClose={() => setShowCreate(false)}
          onCreated={async (id, msg) => {
            setShowCreate(false);
            setNotice(msg);
            await loadBoards(workspaceId);
            setSelectedId(id);
          }}
        />
      ) : null}
    </div>
  );
}

// ---------------------------------------------------------------- create

function CreateBoardDialog(props: {
  workspaceId: string;
  workflows: Array<{ key: string; states: WfStateLite[] }>;
  onClose: () => void;
  onCreated: (id: string, msg: string) => void | Promise<void>;
}) {
  const [key, setKey] = useState("");
  const [name, setName] = useState("");
  const [workflowKey, setWorkflowKey] = useState(props.workflows[0]?.key ?? "");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);

  const wf = props.workflows.find((w) => w.key === workflowKey);

  const submit = async () => {
    if (!key.trim() || !name.trim() || !workflowKey) {
      setError("Key, name and workflow are required.");
      return;
    }
    setBusy(true);
    setError(null);
    try {
      const columns = (wf?.states ?? []).map((s, i) => ({
        key: s.key,
        label: s.label,
        state_keys: [s.key],
        position: i,
        color: s.color || COLUMN_PALETTE[i % COLUMN_PALETTE.length],
      }));
      const res = await rawCall<{ id: string }>("POST", "/boards", {
        workspace_id: props.workspaceId,
        key: key.trim(),
        name: name.trim(),
        workflow_key: workflowKey,
        task_types: [],
        columns,
        swimlanes: { mode: "none" },
        wip: { behavior: "warn" },
        default_view: "kanban",
      });
      await props.onCreated(res.id, `Board "${name.trim()}" created.`);
    } catch (e) {
      setError(errText(e));
    } finally {
      setBusy(false);
    }
  };

  return (
    <Dialog open onClose={props.onClose} title="New board">
      <div className="space-y-3">
        {error ? <Banner kind="error" text={error} /> : null}
        <Field label="Key (stable identifier)">
          <Input value={key} onChange={(e) => setKey(e.target.value)} placeholder="eng_delivery" />
        </Field>
        <Field label="Name">
          <Input value={name} onChange={(e) => setName(e.target.value)} placeholder="Engineering Delivery" />
        </Field>
        <Field label="Workflow">
          <Select value={workflowKey} onChange={(e) => setWorkflowKey(e.target.value)}>
            {props.workflows.map((w) => (
              <option key={w.key} value={w.key}>{w.key}</option>
            ))}
          </Select>
        </Field>
        <p className="text-xs text-slate-500">
          Initial columns mirror the workflow states one-to-one; adjust them after creation.
        </p>
        <div className="flex justify-end gap-2 border-t border-slate-800 pt-3">
          <Button variant="outline" onClick={props.onClose}>Cancel</Button>
          <Button onClick={() => void submit()} disabled={busy}>Create</Button>
        </div>
      </div>
    </Dialog>
  );
}
