/**
 * BoardDesignerPage — board configuration editor.
 *
 * Lists boards per workspace (typed listBoards), loads the full definition
 * via the board snapshot endpoint (getBoardSnapshot -> definition), edits
 * name/key/workflow/task types/columns (key, label, state keys projected
 * from the selected workflow, WIP limit, color), swimlane mode, WIP
 * behavior and default view. Create uses POST /boards and update uses
 * PUT /boards/{id}, with the version that was loaded so that a save over
 * someone else's is refused. A live preview strip renders each column with
 * its color.
 */
import { Suspense, useCallback, useEffect, useMemo, useState } from "react";
import { lazyPart } from "@/lib/lazyPart";
import { useParams } from "react-router-dom";
import {
  api,
  getBoardSnapshot,
  listBoards,
  listTaskTypes,
  listWorkflows,
  listWorkspaces,
  versionConflictDetails,
} from "@/lib/api";
import type { BoardDefinition, WorkflowDefinition } from "@/lib/api";
import { errText } from "@/lib/errors";
import { useFieldError } from "@/lib/useFieldError";
import { readableChip } from "@/lib/color";
import { Badge } from "@/components/ui/Badge";
import { Button } from "@/components/ui/Button";
import { Card } from "@/components/ui/Card";
import { EmptyState } from "@/components/ui/EmptyState";
import { ScrollRegion } from "@/components/ui/ScrollRegion";
import { Input } from "@/components/ui/Input";
import { Select } from "@/components/ui/Select";
import { Spinner } from "@/components/ui/Spinner";
import { Toast, type ToastKind } from "@/components/ui/Toast";
const CreateBoardDialog = lazyPart(() =>
  import("@/features/board/CreateBoardDialog").then((m) => ({ default: m.CreateBoardDialog })),
);
import { BoardTemplateGallery } from "@/features/board/BoardTemplateGallery";
import { useCanCreateBoard } from "@/features/board/useCanCreateBoard";
import { formatNumber } from "@/lib/format";
import { SaveConflictDialog } from "./SaveConflictDialog";
import { conflictRows, mergeEdits, type FieldTexts } from "./saveConflict";

// ---------------------------------------------------------------- helpers

/** A column; settings that this page does not show stay on the object. */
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
  version?: number;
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
  allowed_views: string[];
}

interface WfStateLite {
  key: string;
  label: string;
  color?: string;
}

const SWIMLANE_MODES = ["none", "assignee", "agent", "task_type", "tag", "parent", "custom_field", "state"];
const WIP_BEHAVIORS = ["warn", "block", "require_justification"];
/** The views of a board that names none. */
const DEFAULT_VIEWS = ["kanban", "table", "list"];

const COLUMN_PALETTE = ["#8e2a22", "#2c5677", "#3d6b4f", "#a8731f", "#a33226", "#5b3a6b", "#2f5d5a"];

function asBoard(b: BoardDefinition | undefined | null): BoardDef | null {
  if (!b || !b.id) return null;
  return {
    id: b.id,
    version: b.version,
    workspace_id: b.workspace_id,
    key: b.key,
    name: b.name,
    description: b.description,
    workflow_key: b.workflow_key,
    task_types: b.task_types ?? [],
    columns: (b.columns ?? []).map((c, i) => ({
      ...c,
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
    allowed_views: b.allowed_views?.length ? b.allowed_views : DEFAULT_VIEWS,
  };
}

/**
 * The fields edited since `base`. The server keeps what is left out, so the
 * settings that this page does not show stay as they are.
 */
function changedFields(board: BoardDef, base: BoardDef, workflow?: WorkflowDefinition): Record<string, unknown> {
  const edited = (a: unknown, b: unknown) => JSON.stringify(a) !== JSON.stringify(b);
  const body: Record<string, unknown> = {};
  for (const key of ["name", "description", "workflow_key", "task_types", "default_view"] as const) {
    if (edited(board[key], base[key])) body[key] = board[key];
  }
  let columns = board.columns;
  if (workflow && board.workflow_key !== base.workflow_key) {
    // States of the previous workflow have no checkbox to remove them with.
    const states = new Set(workflowStates(workflow).map((s) => s.key));
    columns = columns.map((c) => ({ ...c, state_keys: c.state_keys.filter((k) => states.has(k)) }));
  }
  if (edited(columns, base.columns)) body.columns = columns.map((c, i) => ({ ...c, position: i }));
  if (board.swimlanes_mode !== base.swimlanes_mode) body.swimlanes = { mode: board.swimlanes_mode };
  if (board.wip_behavior !== base.wip_behavior) body.wip = { behavior: board.wip_behavior };
  return body;
}

/** The board as the texts shown when someone else changed it. */
function boardTexts(b: BoardDef): FieldTexts {
  return {
    Name: b.name,
    Description: b.description ?? "",
    Workflow: b.workflow_key,
    "Task types": b.task_types.join(", "),
    "Column order": b.columns.map((c) => c.label).join(", "),
    ...Object.fromEntries(
      b.columns.map((c) => [
        `Column ${c.key}`,
        [c.label, `states: ${c.state_keys.join(", ") || "none"}`, `WIP: ${c.wip_limit ?? "none"}`, c.color ?? ""]
          .filter(Boolean)
          .join("; "),
      ]),
    ),
    Swimlanes: b.swimlanes_mode,
    "WIP behavior": b.wip_behavior,
    "Default view": b.default_view,
  };
}

function workflowStates(wf: WorkflowDefinition): WfStateLite[] {
  return (wf.document?.states ?? []).map((s) => ({
    key: s.key,
    label: s.label,
    color: s.color,
  }));
}

function Banner({ kind, text, id }: { kind: "error" | "notice"; text: string; id?: string }) {
  return (
    <div
      id={id}
      role={kind === "error" ? "alert" : "status"}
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
  const { errorId, point, at } = useFieldError();
  const [conflict, setConflict] = useState<BoardDef | null>(null);
  const [notice, setNotice] = useState<string | null>(null);
  const [toast, setToast] = useState<{ id: number; kind: ToastKind; message: string } | null>(null);
  const [showCreate, setShowCreate] = useState(false);
  const [showTemplates, setShowTemplates] = useState(false);

  const { canCreate: canCreateBoard } = useCanCreateBoard(workspaceId || null);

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

  const saveBoard = async (board: BoardDef, base: BoardDef) => {
    setBusy(true);
    setError(null);
    point(null);
    setNotice(null);
    try {
      await api.put(`/boards/${board.id}`, {
        ...changedFields(board, base, workflows.find((w) => w.key === board.workflow_key)),
        expected_version: board.version,
      });
      setConflict(null);
      setNotice("Board saved.");
      await loadBoard(board.id);
      await loadBoards(workspaceId);
    } catch (e) {
      try {
        if (!versionConflictDetails(e)) throw e;
        // Keep the form; show what is stored now and ask what to do.
        setConflict(asBoard((await getBoardSnapshot(board.id)).definition));
      } catch (failure) {
        setConflict(null);
        setError(errText(failure));
        point(failure);
      }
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
        <div className="ml-auto flex w-full flex-wrap items-center gap-2 sm:w-auto">
          <span className="shrink-0 text-sm text-slate-400">Workspace</span>
          <Select aria-label="Workspace" className="min-w-0 flex-1 sm:w-52" value={workspaceId} onChange={(e) => setWorkspaceId(e.target.value)}>
            {workspaces.map((w) => (
              <option key={w.id} value={w.id}>{w.name}</option>
            ))}
          </Select>
          <Button
            variant="outline"
            className="shrink-0 whitespace-nowrap"
            onClick={() => setShowTemplates(true)}
            disabled={!workspaceId}
          >
            Templates
          </Button>
          <Button
            variant="outline"
            className="shrink-0 whitespace-nowrap"
            onClick={() => setShowCreate(true)}
            disabled={!workspaceId || !canCreateBoard}
          >
            New board
          </Button>
        </div>
      </div>

      {error ? <Banner id={errorId} kind="error" text={error} /> : null}
      {notice ? <Banner kind="notice" text={notice} /> : null}

      <div className="grid grid-cols-1 gap-4 lg:grid-cols-[minmax(240px,1fr)_3fr]">
        <Card className="min-w-0 p-3">
          <h2 className="mb-2 text-xs font-semibold uppercase tracking-wide text-slate-400">
            Boards ({formatNumber(boards.length)})
          </h2>
          {loading ? (
            <div className="flex items-center gap-2 p-2 text-sm text-slate-400">
              <Spinner label="" /> Loading...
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

        <Card className="min-w-0 p-4">
          {!board ? (
            <EmptyState title="Select a board" description="Pick a board on the left, or create a new one." />
          ) : busy && !savedBoard ? (
            <div className="flex items-center gap-2 p-4 text-sm text-slate-400">
              <Spinner label="" /> Loading board...
            </div>
          ) : (
            <div className="space-y-4">
              <div className="flex flex-wrap items-center gap-2">
                <h2 className="text-base font-semibold text-slate-100">{board.name}</h2>
                <Badge className="font-mono normal-case">{board.key}</Badge>
                {dirty ? <Badge variant="amber">unsaved changes</Badge> : null}
                <span className="ml-auto">
                  <Button size="sm" onClick={() => void saveBoard(board, savedBoard ?? board)} disabled={busy}>Save board</Button>
                </span>
              </div>

              <div className="grid grid-cols-1 gap-3 md:grid-cols-4">
                <Field label="Name">
                  <Input {...at("name")} value={board.name} onChange={(e) => setBoard({ ...board, name: e.target.value })} />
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
                    {[...new Set([...board.allowed_views, board.default_view])].map((v) => (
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
                  Columns ({formatNumber(board.columns.length)})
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
                          <Input {...at(`columns[${i}].key`)} className="w-32" value={c.key} onChange={(e) => patchColumn(i, { key: e.target.value })} />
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
                            className="inline-flex min-h-6 min-w-6 items-center justify-center text-xs text-red-400 hover:text-red-300"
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
                <ScrollRegion label="Column preview" className="flex gap-2 overflow-x-auto rounded border border-slate-800 bg-slate-950 p-2 print:flex-wrap">
                  {board.columns.map((c, i) => (
                    <div key={i} className="min-w-[130px] flex-1 rounded border border-slate-800 bg-slate-900/60">
                      <div
                        className="rounded-t px-2 py-1 text-xs font-semibold"
                        style={readableChip(c.color)}
                      >
                        {c.label}
                      </div>
                      <div className="px-2 py-1.5 text-[11px] text-slate-400">
                        <div className="truncate font-mono">{c.key}</div>
                        <div>states: {c.state_keys.length > 0 ? c.state_keys.join(", ") : "none"}</div>
                        <div>WIP: {formatNumber(c.wip_limit, "none")}</div>
                      </div>
                    </div>
                  ))}
                  {board.columns.length === 0 ? (
                    <p className="p-2 text-sm text-slate-500">No columns defined.</p>
                  ) : null}
                </ScrollRegion>
              </div>
            </div>
          )}
        </Card>
      </div>

      {conflict && board && savedBoard && conflict.id === board.id ? (
        <SaveConflictDialog
          what="board"
          rows={conflictRows(
            boardTexts(savedBoard),
            boardTexts(conflict),
            boardTexts(mergeEdits(savedBoard, board, conflict)),
          )}
          pending={busy}
          onReload={() => {
            setBoard(conflict);
            setSavedBoard(conflict);
            setConflict(null);
          }}
          onSaveAgain={() => void saveBoard(mergeEdits(savedBoard, board, conflict), conflict)}
          onClose={() => setConflict(null)}
        />
      ) : null}
      {showTemplates && workspaceId ? (
        <BoardTemplateGallery
          open
          workspaceId={workspaceId}
          onClose={() => setShowTemplates(false)}
          onImported={(result) => {
            const imported = result.board_id;
            setToast({ id: Date.now(), kind: "success", message: "Board template imported." });
            if (imported) {
              void loadBoards(workspaceId).then(() => setSelectedId(imported));
            }
          }}
        />
      ) : null}
      {showCreate && workspaceId ? (
        <Suspense fallback={null}>
        <CreateBoardDialog
          workspaceId={workspaceId}
          onClose={() => setShowCreate(false)}
          onCreated={async (created) => {
            setShowCreate(false);
            setToast({ id: Date.now(), kind: "success", message: `Board "${created.name}" created.` });
            await loadBoards(workspaceId);
            setSelectedId(created.id);
          }}
        />
        </Suspense>
      ) : null}
      {toast ? (
        <Toast key={toast.id} message={toast.message} kind={toast.kind} onDismiss={() => setToast(null)} />
      ) : null}
    </div>
  );
}

