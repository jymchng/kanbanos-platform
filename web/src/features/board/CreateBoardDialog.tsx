import React, { useEffect, useId, useMemo, useRef, useState } from "react";
import { useQuery } from "@tanstack/react-query";
import {
  ApiError,
  createBoard,
  listTaskTypes,
  listWorkflows,
  searchHierarchy,
  type BoardDefinition,
  type CreateBoardInput,
  type WorkflowDefinition,
} from "@/lib/api";
import { Button } from "@/components/ui/Button";
import { Dialog } from "@/components/ui/Dialog";
import { Input } from "@/components/ui/Input";
import { Select } from "@/components/ui/Select";
import { Textarea } from "@/components/ui/Textarea";
import { formatNumber } from "@/lib/format";

const KEY_PATTERN = /^[a-z][a-z0-9_]{1,63}$/;

type FieldKey = "name" | "key" | "workflow" | "columns" | "views" | "general";
type FieldErrors = Partial<Record<FieldKey, string>>;

export interface CreateBoardDialogProps {
  workspaceId: string;
  onClose: () => void;
  /** Called with the persisted board so the caller can navigate optimistically. */
  onCreated: (board: BoardDefinition) => void;
}

function slugifyKey(name: string): string {
  const slug = name
    .toLowerCase()
    .trim()
    .replace(/[^a-z0-9]+/g, "_")
    .replace(/^_+|_+$/g, "")
    .slice(0, 64);
  if (!slug) return "";
  return /^[a-z]/.test(slug) ? slug : `b_${slug}`.slice(0, 64);
}

/** Attach a server validation message to the form field it talks about. */
function fieldFromServerMessage(message: string): FieldKey {
  const m = message.toLowerCase();
  if (m.startsWith("workspace_id")) return "general";
  if (m.startsWith("key") || m.includes("board key")) return "key";
  if (m.startsWith("name")) return "name";
  if (m.startsWith("workflow_key") || m.startsWith("workflow")) return "workflow";
  if (m.includes("column")) return "columns";
  if (m.includes("default_view") || m.includes("allowed_views")) return "views";
  return "general";
}

function Field(props: { label: string; error?: string; hint?: string; children: React.ReactNode }) {
  const id = useId();
  const errorId = `${id}-error`;
  const hintId = `${id}-hint`;
  const describedBy = props.error ? errorId : props.hint ? hintId : undefined;
  // The error/hint lives inside the label, so without this the message would
  // become part of the control's accessible name instead of its description.
  const child = React.isValidElement(props.children)
    ? (() => {
        const element = props.children as React.ReactElement<Record<string, unknown>>;
        const existingDescribedBy = element.props["aria-describedby"];
        const mergedDescribedBy =
          [existingDescribedBy, describedBy].filter(Boolean).join(" ") || undefined;
        return React.cloneElement(element, {
          "aria-invalid": props.error ? true : element.props["aria-invalid"],
          "aria-describedby": mergedDescribedBy,
        });
      })()
    : props.children;
  return (
    <div className="block text-sm">
      <label className="block">
        <span className="mb-1 block text-slate-300">{props.label}</span>
        {child}
      </label>
      {props.error ? (
        <span id={errorId} role="alert" className="mt-1 block text-xs text-red-400">
          {props.error}
        </span>
      ) : null}
      {!props.error && props.hint ? (
        <span id={hintId} className="mt-1 block text-xs text-slate-500">
          {props.hint}
        </span>
      ) : null}
    </div>
  );
}

export function CreateBoardDialog({ workspaceId, onClose, onCreated }: CreateBoardDialogProps) {
  const [name, setName] = useState("");
  const [key, setKey] = useState("");
  const [keyEdited, setKeyEdited] = useState(false);
  const [description, setDescription] = useState("");
  const [icon, setIcon] = useState("");
  const [color, setColor] = useState("#6366f1");
  const [typeKey, setTypeKey] = useState("kanban");
  const [workflowKey, setWorkflowKey] = useState("");
  const [taskTypes, setTaskTypes] = useState<string[]>([]);
  const [ownerNodeId, setOwnerNodeId] = useState("");
  const [errors, setErrors] = useState<FieldErrors>({});
  const [busy, setBusy] = useState(false);
  const formRef = useRef<HTMLDivElement>(null);

  // Move focus to the first invalid control (or the general alert) so a
  // keyboard user is not left on the submit button after a failed submit.
  useEffect(() => {
    if (Object.keys(errors).length === 0) return;
    const target =
      formRef.current?.querySelector<HTMLElement>('[aria-invalid="true"]') ??
      formRef.current?.querySelector<HTMLElement>('[role="alert"][tabindex]');
    target?.focus();
  }, [errors]);

  const workflowsQuery = useQuery({
    queryKey: ["workflows"],
    queryFn: ({ signal }) => listWorkflows(signal),
  });
  const taskTypesQuery = useQuery({
    queryKey: ["task-types"],
    queryFn: ({ signal }) => listTaskTypes(signal),
  });
  const nodesQuery = useQuery({
    queryKey: ["hierarchy-search", workspaceId, ""],
    queryFn: ({ signal }) => searchHierarchy(workspaceId, "", { limit: 200 }, signal),
  });

  const workflows = useMemo(() => workflowsQuery.data?.items ?? [], [workflowsQuery.data]);

  useEffect(() => {
    if (!workflowKey && workflows.length > 0) setWorkflowKey(workflows[0].key);
  }, [workflowKey, workflows]);

  const workflow: WorkflowDefinition | undefined = workflows.find((w) => w.key === workflowKey);

  const columns = useMemo(
    () =>
      (workflow?.document?.states ?? []).map((state, index) => ({
        key: state.key,
        label: state.label,
        state_keys: [state.key],
        position: index,
        ...(state.color ? { color: state.color } : {}),
      })),
    [workflow],
  );

  const matchingTaskTypes = useMemo(
    () => (taskTypesQuery.data?.items ?? []).filter((type) => !workflowKey || type.workflow_key === workflowKey),
    [taskTypesQuery.data, workflowKey],
  );

  const nodes = useMemo(
    () => [...(nodesQuery.data?.items ?? [])].sort((a, b) => a.path.localeCompare(b.path)),
    [nodesQuery.data],
  );

  const handleNameChange = (value: string) => {
    setName(value);
    if (!keyEdited) setKey(slugifyKey(value));
  };

  const toggleTaskType = (key: string) => {
    setTaskTypes((current) => (current.includes(key) ? current.filter((k) => k !== key) : [...current, key]));
  };

  const validate = (): FieldErrors => {
    const next: FieldErrors = {};
    if (!name.trim()) next.name = "Name is required.";
    if (!key.trim()) next.key = "Key is required.";
    else if (!KEY_PATTERN.test(key.trim()))
      next.key = "Use a lowercase snake_case key: 2-64 characters, starting with a letter.";
    if (!workflowKey) next.workflow = "Select a workflow.";
    if (columns.length === 0) next.columns = "The selected workflow has no states to project into columns.";
    return next;
  };

  const submit = async () => {
    const clientErrors = validate();
    setErrors(clientErrors);
    if (Object.keys(clientErrors).length > 0) return;

    const input: CreateBoardInput = {
      workspace_id: workspaceId,
      key: key.trim(),
      name: name.trim(),
      description: description.trim(),
      icon: icon.trim(),
      color,
      type_key: typeKey.trim() || "kanban",
      workflow_key: workflowKey,
      task_types: taskTypes,
      owner_node_id: ownerNodeId || null,
      columns,
      swimlanes: { mode: "none" },
      wip: { behavior: "warn" },
      default_view: "kanban",
      allowed_views: ["kanban", "table", "list"],
    };

    setBusy(true);
    try {
      const board = await createBoard(input);
      onCreated(board);
    } catch (err) {
      if (err instanceof ApiError) {
        setErrors({ [fieldFromServerMessage(err.message)]: err.message });
      } else {
        setErrors({ general: err instanceof Error ? err.message : "Failed to create the board." });
      }
    } finally {
      setBusy(false);
    }
  };

  const errorBanner =
    errors.general ?? (errors.columns ? errors.columns : errors.views ? errors.views : null);

  return (
    <Dialog open onClose={onClose} title="New board" widthClassName="max-w-2xl">
      <div className="space-y-4" ref={formRef}>
        {errorBanner ? (
          <div role="alert" tabIndex={-1} className="rounded border border-red-900 bg-red-950/60 px-3 py-2 text-sm text-red-200 outline-none focus-visible:ring-2 focus-visible:ring-red-500">
            {errorBanner}
          </div>
        ) : null}

        <div className="grid grid-cols-1 gap-3 md:grid-cols-2">
          <Field label="Name" error={errors.name}>
            <Input value={name} onChange={(e) => handleNameChange(e.target.value)} placeholder="Engineering Delivery" data-autofocus />
          </Field>
          <Field label="Key" error={errors.key} hint="Stable identifier used by the API and MCP tools.">
            <Input
              className="font-mono"
              value={key}
              onChange={(e) => {
                setKeyEdited(true);
                setKey(e.target.value);
              }}
              placeholder="eng_delivery"
            />
          </Field>
        </div>

        <Field label="Description">
          <Textarea
            rows={2}
            value={description}
            onChange={(e) => setDescription(e.target.value)}
            placeholder="What work does this board track?"
          />
        </Field>

        <div className="grid grid-cols-1 gap-3 md:grid-cols-4">
          <Field label="Icon">
            <Input value={icon} onChange={(e) => setIcon(e.target.value)} placeholder="Optional" />
          </Field>
          <Field label="Color">
            <input
              type="color"
              aria-label="Board color"
              className="h-9 w-full cursor-pointer rounded-md border border-slate-700 bg-slate-900 px-1"
              value={color}
              onChange={(e) => setColor(e.target.value)}
            />
          </Field>
          <Field label="Board type" hint="Configuration key.">
            <Input value={typeKey} onChange={(e) => setTypeKey(e.target.value)} placeholder="kanban" />
          </Field>
          <Field label="Owner node" hint="Optional hierarchy scope.">
            <Select value={ownerNodeId} onChange={(e) => setOwnerNodeId(e.target.value)}>
              <option value="">No owner node</option>
              {nodes.map((node) => (
                <option key={node.id} value={node.id}>
                  {`${"\u00a0\u00a0".repeat(node.depth)}${node.name} (${node.node_type_key})`}
                </option>
              ))}
            </Select>
          </Field>
        </div>

        <div className="grid grid-cols-1 gap-3 md:grid-cols-2">
          <Field label="Workflow" error={errors.workflow}>
            <Select
              value={workflowKey}
              onChange={(e) => {
                setWorkflowKey(e.target.value);
                setTaskTypes([]);
              }}
            >
              {workflows.length === 0 ? <option value="">No workflows published</option> : null}
              {workflows.map((wf) => (
                <option key={wf.key} value={wf.key}>
                  {wf.key} (v{wf.version})
                </option>
              ))}
            </Select>
          </Field>
          <Field label="Task types">
            <div className="max-h-24 overflow-y-auto rounded-md border border-slate-700 bg-slate-900 px-2 py-1.5">
              {matchingTaskTypes.length === 0 ? (
                <span className="text-xs text-slate-500">No task types for this workflow.</span>
              ) : (
                matchingTaskTypes.map((type) => (
                  <label key={type.key} className="flex items-center gap-2 py-0.5 text-sm text-slate-300">
                    <input
                      type="checkbox"
                      checked={taskTypes.includes(type.key)}
                      onChange={() => toggleTaskType(type.key)}
                    />
                    {type.name}
                  </label>
                ))
              )}
            </div>
          </Field>
        </div>

        <div>
          <h3 className="mb-1 text-xs font-semibold uppercase tracking-wide text-slate-400">
            Columns ({formatNumber(columns.length)})
          </h3>
          {columns.length === 0 ? (
            <p className="text-xs text-amber-300">Select a workflow with states to preview the initial columns.</p>
          ) : (
            <div className="flex flex-wrap gap-1.5">
              {columns.map((column) => (
                <span
                  key={column.key}
                  className="rounded border border-slate-700 px-2 py-0.5 text-xs text-slate-300"
                  style={column.color ? { borderColor: column.color } : undefined}
                >
                  {column.label}
                </span>
              ))}
            </div>
          )}
          <p className="mt-1 text-xs text-slate-500">
            Columns mirror the workflow states one-to-one; adjust them later in the Board Designer.
          </p>
        </div>

        <div className="flex justify-end gap-2 border-t border-slate-800 pt-3">
          <Button variant="outline" onClick={onClose}>
            Cancel
          </Button>
          <Button onClick={() => void submit()} disabled={busy}>
            {busy ? "Creating..." : "Create board"}
          </Button>
        </div>
      </div>
    </Dialog>
  );
}
