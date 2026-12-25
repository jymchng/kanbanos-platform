import { FormEvent, useEffect, useId, useMemo, useRef, useState } from "react";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import { ApiError, createTask, type EntityAttribute, listBoards, listCardTemplates, listTaskTypes, searchHierarchy, Task } from "@/lib/api";
import { useOfflineMutation } from "@/lib/offline";
import { Dialog } from "@/components/ui/Dialog";
import { Button } from "@/components/ui/Button";
import { Input } from "@/components/ui/Input";
import { Select } from "@/components/ui/Select";
import { Spinner } from "@/components/ui/Spinner";
import { Textarea } from "@/components/ui/Textarea";
import { AttributeField, fieldValue, initialInput, isBlank, type FieldInput } from "@/features/task/AttributeField";
import { formatNumber } from "@/lib/format";

/** The attributes typed as JSON, or null while the text is not a JSON object. */
function parseAttributes(text: string): Record<string, unknown> | null {
  try {
    const parsed: unknown = JSON.parse(text.trim() || "{}");
    return parsed !== null && typeof parsed === "object" && !Array.isArray(parsed)
      ? (parsed as Record<string, unknown>)
      : null;
  } catch {
    return null;
  }
}

const PRIORITIES = ["critical", "high", "medium", "low"] as const;

export interface CreateTaskDialogProps {
  open: boolean;
  onClose: () => void;
  workspaceId: string;
  defaultBoardId?: string;
  onCreated?: (task: Task) => void;
}

export function CreateTaskDialog({ open, onClose, workspaceId, defaultBoardId, onCreated }: CreateTaskDialogProps) {
  const queryClient = useQueryClient();
  const [templateId, setTemplateId] = useState("");
  const [typeKey, setTypeKey] = useState("");
  const [title, setTitle] = useState("");
  const [description, setDescription] = useState("");
  const [priority, setPriority] = useState("medium");
  const [boardId, setBoardId] = useState(defaultBoardId ?? "");
  const [nodeId, setNodeId] = useState("");
  const [attributesText, setAttributesText] = useState("{}");
  // Required attributes have their own inputs; only what the user entered.
  const [requiredEdits, setRequiredEdits] = useState<Record<string, FieldInput>>({});
  const [missing, setMissing] = useState<ReadonlySet<string>>(new Set());
  const [error, setError] = useState<string | null>(null);
  const errorId = useId();
  const titleRef = useRef<HTMLInputElement>(null);

  const formRef = useRef<HTMLFormElement>(null);
  useEffect(() => {
    if (missing.size > 0) formRef.current?.querySelector<HTMLElement>("[aria-invalid]")?.focus();
  }, [missing]);

  const taskTypesQuery = useQuery({
    queryKey: ["task-types"],
    queryFn: ({ signal }) => listTaskTypes(signal),
    enabled: open,
  });
  const templatesQuery = useQuery({
    queryKey: ["card-templates", workspaceId],
    queryFn: ({ signal }) => listCardTemplates(workspaceId, signal),
    enabled: open && workspaceId !== "",
  });
  const boardsQuery = useQuery({
    queryKey: ["boards", workspaceId],
    queryFn: ({ signal }) => listBoards(workspaceId, signal),
    enabled: open && workspaceId !== "",
  });
  const nodesQuery = useQuery({
    queryKey: ["hierarchy-search", workspaceId, ""],
    queryFn: ({ signal }) => searchHierarchy(workspaceId, "", { limit: 200 }, signal),
    enabled: open && workspaceId !== "",
  });

  useEffect(() => {
    if (!open) return;
    setTemplateId("");
    setTitle("");
    setDescription("");
    setPriority("medium");
    setBoardId(defaultBoardId ?? "");
    setNodeId("");
    setAttributesText("{}");
    setRequiredEdits({});
    setMissing(new Set());
    setError(null);
  }, [open, defaultBoardId]);

  useEffect(() => {
    if (!open) return;
    if (typeKey) return;
    const first = (taskTypesQuery.data ?? [])[0];
    if (first) setTypeKey(first.key);
  }, [open, typeKey, taskTypesQuery.data]);

  const selectedType = useMemo(
    () => (taskTypesQuery.data ?? []).find((type) => type.key === typeKey) ?? null,
    [taskTypesQuery.data, typeKey],
  );
  const selectedTemplate = useMemo(
    () => (templatesQuery.data ?? []).find((template) => template.id === templateId) ?? null,
    [templatesQuery.data, templateId],
  );
  const applyTemplate = (nextId: string) => {
    setTemplateId(nextId);
    const template = (templatesQuery.data ?? []).find((entry) => entry.id === nextId);
    if (!template) return;
    setTypeKey(template.type_key);
    setRequiredEdits({});
    setMissing(new Set());
    if (template.priority) setPriority(template.priority);
    if (template.description) setDescription(template.description);
    if (template.board_id) setBoardId(template.board_id);
    if (template.attributes && Object.keys(template.attributes).length > 0) {
      setAttributesText(JSON.stringify(template.attributes, null, 2));
    }
  };
  const requiredAttributes = (selectedType?.attribute_schema ?? []).filter((attribute) => attribute.required);
  const typedAttributes = parseAttributes(attributesText);
  const requiredInput = (attribute: EntityAttribute): FieldInput =>
    requiredEdits[attribute.key] ??
    initialInput(attribute, typedAttributes?.[attribute.key] ?? attribute.default_value);
  const attributeKeys = (selectedType?.attribute_schema ?? []).map((attribute) => attribute.key);

  const createMutation = useOfflineMutation({
    mutationFn: async (): Promise<Task> => {
      if (!typedAttributes) throw new Error("Attributes must be a JSON object");
      const attributes = { ...typedAttributes };
      for (const attribute of requiredAttributes) {
        attributes[attribute.key] = fieldValue(attribute, requiredInput(attribute));
      }
      return createTask({
        workspace_id: workspaceId,
        template_id: templateId || undefined,
        type_key: typeKey,
        title: title.trim(),
        description: description.trim() || undefined,
        priority,
        attributes,
        board_id: boardId || undefined,
        node_id: nodeId || undefined,
      });
    },
    onSuccess: (task) => {
      void queryClient.invalidateQueries({ queryKey: ["tasks"] });
      void queryClient.invalidateQueries({ queryKey: ["board-snapshot"] });
      onCreated?.(task);
      onClose();
    },
    onError: (err: unknown) => {
      setError(err instanceof ApiError ? `${err.message} (${err.code})` : err instanceof Error ? err.message : "Failed to create task");
    },
  });

  const handleSubmit = (event: FormEvent<HTMLFormElement>) => {
    event.preventDefault();
    if (!title.trim()) {
      setError("Title is required");
      titleRef.current?.focus();
      return;
    }
    if (!typeKey) {
      setError("Select a task type");
      document.getElementById("ct-type")?.focus();
      return;
    }
    const blank = requiredAttributes.filter((attribute) => isBlank(requiredInput(attribute)));
    setMissing(new Set(blank.map((attribute) => attribute.key)));
    if (blank.length > 0) {
      setError(null);
      return;
    }
    createMutation.mutate();
  };

  return (
    <Dialog open={open} onClose={onClose} title="New Task" widthClassName="max-w-lg">
      <form ref={formRef} onSubmit={handleSubmit} className="space-y-4">
        <div className="space-y-1.5">
          <label htmlFor="ct-template" className="block font-mono text-[10px] uppercase tracking-label text-slate-500">
            Template
          </label>
          <Select id="ct-template" value={templateId} onChange={(event) => applyTemplate(event.target.value)}>
            <option value="">Blank / custom</option>
            {(templatesQuery.data ?? []).filter((template) => template.active).map((template) => (
              <option key={template.id} value={template.id}>
                {template.name}
              </option>
            ))}
          </Select>
          {selectedTemplate ? (
            <p className="text-[10px] leading-4 text-slate-500">
              {selectedTemplate.required_fields?.length
                ? `Required: ${selectedTemplate.required_fields.join(", ")} · `
                : ""}
              {formatNumber(selectedTemplate.checklist?.length ?? 0)} checklist items ·{" "}
              {formatNumber(selectedTemplate.default_labels?.length ?? 0)} labels ·{" "}
              {formatNumber(selectedTemplate.default_assignee_ids?.length ?? 0)} assignees
            </p>
          ) : null}
        </div>

        <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
          <div className="space-y-1.5">
            <label htmlFor="ct-type" className="block font-mono text-[10px] uppercase tracking-label text-slate-500">
              Type
            </label>
            <Select
              id="ct-type"
              aria-invalid={error === "Select a task type" ? true : undefined}
              aria-describedby={error === "Select a task type" ? errorId : undefined}
              value={typeKey}
              onChange={(event) => {
                setTypeKey(event.target.value);
                // The template was validated against the previous type.
                setTemplateId("");
                setRequiredEdits({});
                setMissing(new Set());
              }}
            >
              {taskTypesQuery.isLoading ? <option value="">Loading...</option> : null}
              {(taskTypesQuery.data ?? []).map((type) => (
                <option key={type.key} value={type.key}>
                  {type.name}
                </option>
              ))}
            </Select>
          </div>
          <div className="space-y-1.5">
            <label htmlFor="ct-priority" className="block font-mono text-[10px] uppercase tracking-label text-slate-500">
              Priority
            </label>
            <Select id="ct-priority" value={priority} onChange={(event) => setPriority(event.target.value)}>
              {PRIORITIES.map((value) => (
                <option key={value} value={value}>
                  {value}
                </option>
              ))}
            </Select>
          </div>
        </div>

        <div className="space-y-1.5">
          <label htmlFor="ct-title" className="block font-mono text-[10px] uppercase tracking-label text-slate-500">
            Title
          </label>
          <Input
            id="ct-title"
            ref={titleRef}
            aria-invalid={error === "Title is required" ? true : undefined}
            aria-describedby={error === "Title is required" ? errorId : undefined}
            value={title}
            onChange={(event) => setTitle(event.target.value)}
            placeholder="Short summary"
            data-autofocus
          />
        </div>

        {requiredAttributes.map((attribute) => (
          <AttributeField
            key={`${typeKey}:${attribute.key}`}
            attr={attribute}
            required
            error={missing.has(attribute.key) ? `${attribute.label || attribute.key} is required` : undefined}
            value={requiredInput(attribute)}
            onChange={(next) => setRequiredEdits((current) => ({ ...current, [attribute.key]: next }))}
          />
        ))}

        <div className="space-y-1.5">
          <label htmlFor="ct-description" className="block font-mono text-[10px] uppercase tracking-label text-slate-500">
            Description
          </label>
          <Textarea
            id="ct-description"
            rows={4}
            value={description}
            onChange={(event) => setDescription(event.target.value)}
            placeholder="Details, acceptance criteria, links..."
          />
        </div>

        <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
          <div className="space-y-1.5">
            <label htmlFor="ct-board" className="block font-mono text-[10px] uppercase tracking-label text-slate-500">
              Board (optional)
            </label>
            <Select id="ct-board" value={boardId} onChange={(event) => setBoardId(event.target.value)}>
              <option value="">None</option>
              {(boardsQuery.data ?? []).map((board) => (
                <option key={board.id} value={board.id}>
                  {board.name}
                </option>
              ))}
            </Select>
          </div>
          <div className="space-y-1.5">
            <label htmlFor="ct-node" className="block font-mono text-[10px] uppercase tracking-label text-slate-500">
              Node (optional)
            </label>
            <Select id="ct-node" value={nodeId} onChange={(event) => setNodeId(event.target.value)}>
              <option value="">None</option>
              {(nodesQuery.data ?? []).map((node) => (
                <option key={node.id} value={node.id}>
                  {"\u00A0".repeat(node.depth * 2)}
                  {node.name}
                </option>
              ))}
            </Select>
          </div>
        </div>

        <div className="space-y-1.5">
          <label htmlFor="ct-attributes" className="block font-mono text-[10px] uppercase tracking-label text-slate-500">
            Attributes (JSON)
          </label>
          <Textarea
            id="ct-attributes"
            rows={4}
            value={attributesText}
            onChange={(event) => setAttributesText(event.target.value)}
            placeholder='{"field": "value"}'
            className="font-mono text-xs"
          />
          {attributeKeys.length > 0 ? (
            <p className="text-[10px] text-slate-500">Schema keys: {attributeKeys.join(", ")}</p>
          ) : (
            <p className="text-[10px] text-slate-500">The selected type defines no attribute schema.</p>
          )}
        </div>

        {error ? (
          <div id={errorId} role="alert" className="rounded border border-red-700 bg-red-950 px-3 py-2 text-xs leading-5 text-red-300">
            {error}
          </div>
        ) : null}

        <div className="flex items-center justify-end gap-2 pt-1">
          <Button variant="ghost" onClick={onClose} disabled={createMutation.isPending}>
            Cancel
          </Button>
          <Button type="submit" disabled={createMutation.isPending}>
            {createMutation.isPending ? (
              <>
                <Spinner className="h-4 w-4" label="" />
                Creating
              </>
            ) : (
              "Create task"
            )}
          </Button>
        </div>
      </form>
    </Dialog>
  );
}
