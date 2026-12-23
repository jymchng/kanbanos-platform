import { FormEvent, useEffect, useId, useMemo, useRef, useState } from "react";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import { ApiError, createTask, listBoards, listTaskTypes, searchHierarchy, Task } from "@/lib/api";
import { useOfflineMutation } from "@/lib/offline";
import { Dialog } from "@/components/ui/Dialog";
import { Button } from "@/components/ui/Button";
import { Input } from "@/components/ui/Input";
import { Select } from "@/components/ui/Select";
import { Spinner } from "@/components/ui/Spinner";
import { Textarea } from "@/components/ui/Textarea";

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
  const [typeKey, setTypeKey] = useState("");
  const [title, setTitle] = useState("");
  const [description, setDescription] = useState("");
  const [priority, setPriority] = useState("medium");
  const [boardId, setBoardId] = useState(defaultBoardId ?? "");
  const [nodeId, setNodeId] = useState("");
  const [attributesText, setAttributesText] = useState("{}");
  const [error, setError] = useState<string | null>(null);
  const errorId = useId();
  const titleRef = useRef<HTMLInputElement>(null);

  const taskTypesQuery = useQuery({
    queryKey: ["task-types"],
    queryFn: ({ signal }) => listTaskTypes(signal),
    enabled: open,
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
    setTitle("");
    setDescription("");
    setPriority("medium");
    setBoardId(defaultBoardId ?? "");
    setNodeId("");
    setAttributesText("{}");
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
  const attributeKeys = (selectedType?.attribute_schema ?? []).map((attribute) => attribute.key);

  const createMutation = useOfflineMutation({
    mutationFn: async (): Promise<Task> => {
      let attributes: Record<string, unknown> = {};
      const raw = attributesText.trim();
      if (raw) {
        const parsed: unknown = JSON.parse(raw);
        if (parsed === null || typeof parsed !== "object" || Array.isArray(parsed)) {
          throw new Error("Attributes must be a JSON object");
        }
        attributes = parsed as Record<string, unknown>;
      }
      return createTask({
        workspace_id: workspaceId,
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
    createMutation.mutate();
  };

  return (
    <Dialog open={open} onClose={onClose} title="New Task" widthClassName="max-w-lg">
      <form onSubmit={handleSubmit} className="space-y-4">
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
              onChange={(event) => setTypeKey(event.target.value)}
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
