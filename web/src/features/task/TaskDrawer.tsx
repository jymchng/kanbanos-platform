import { useEffect, useState } from "react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import {
  addTaskComment,
  ApiError,
  cancelTask,
  getTask,
  getTaskTransitions,
  listIdentities,
  listTaskComments,
  restoreTask,
  transitionTask,
  updateTask,
} from "@/lib/api";
import { Drawer } from "@/components/ui/Drawer";
import { Badge, priorityVariant, stateVariant } from "@/components/ui/Badge";
import { Button } from "@/components/ui/Button";
import { Input } from "@/components/ui/Input";
import { Spinner } from "@/components/ui/Spinner";
import { Textarea } from "@/components/ui/Textarea";
import { Toast } from "@/components/ui/Toast";
import { CancelTaskDialog } from "@/features/task/CancelTaskDialog";

function formatDate(iso?: string | null): string {
  if (!iso) return "";
  const date = new Date(iso);
  return Number.isNaN(date.getTime()) ? "" : date.toLocaleString();
}

function initialsOf(name: string): string {
  const parts = name.trim().split(/\s+/).filter(Boolean);
  if (parts.length === 0) return "?";
  return (
    parts
      .slice(0, 2)
      .map((part) => part.charAt(0).toUpperCase())
      .join("") || "?"
  );
}

export interface TaskDrawerProps {
  taskId: string | null;
  onClose: () => void;
}

export default function TaskDrawer({ taskId, onClose }: TaskDrawerProps) {
  const queryClient = useQueryClient();
  const [titleDraft, setTitleDraft] = useState<string | null>(null);
  const [descriptionDraft, setDescriptionDraft] = useState<string | null>(null);
  const [commentDraft, setCommentDraft] = useState("");
  const [error, setError] = useState<string | null>(null);
  const [cancelOpen, setCancelOpen] = useState(false);
  const [toast, setToast] = useState<string | null>(null);

  const taskQuery = useQuery({
    queryKey: ["task", taskId],
    queryFn: () => getTask(taskId as string),
    enabled: !!taskId,
  });
  const transitionsQuery = useQuery({
    queryKey: ["task-transitions", taskId],
    queryFn: () => getTaskTransitions(taskId as string),
    enabled: !!taskId,
  });
  const commentsQuery = useQuery({
    queryKey: ["task-comments", taskId],
    queryFn: () => listTaskComments(taskId as string),
    enabled: !!taskId,
  });
  const identitiesQuery = useQuery({ queryKey: ["identities"], queryFn: () => listIdentities({ limit: 500 }) });

  const task = taskQuery.data;
  const loadedTaskId = task?.id ?? taskId;

  useEffect(() => {
    setError(null);
    setTitleDraft(null);
    setDescriptionDraft(null);
  }, [taskId]);

  const invalidateTaskViews = () => {
    void queryClient.invalidateQueries({ queryKey: ["task", taskId] });
    void queryClient.invalidateQueries({ queryKey: ["task-transitions", taskId] });
    void queryClient.invalidateQueries({ queryKey: ["task-comments", taskId] });
    void queryClient.invalidateQueries({ queryKey: ["board-snapshot"] });
    void queryClient.invalidateQueries({ queryKey: ["tasks"] });
  };

  const saveMutation = useMutation({
    mutationFn: (input: { title?: string; description?: string }) => {
      if (!task) throw new Error("Task is not loaded");
      return updateTask(task.id, input, task.version);
    },
    onSuccess: (updated) => {
      setError(null);
      queryClient.setQueryData(["task", taskId], updated);
      void queryClient.invalidateQueries({ queryKey: ["board-snapshot"] });
      void queryClient.invalidateQueries({ queryKey: ["tasks"] });
      setTitleDraft(null);
      setDescriptionDraft(null);
    },
    onError: (err: unknown) => {
      setError(err instanceof ApiError ? `${err.message} (${err.code})` : "Failed to save task");
    },
  });

  const transitionMutation = useMutation({
    mutationFn: (key: string) => {
      if (!task) throw new Error("Task is not loaded");
      return transitionTask(task.id, key);
    },
    onSuccess: () => {
      setError(null);
      invalidateTaskViews();
    },
    onError: (err: unknown) => {
      setError(err instanceof ApiError ? `${err.message} (${err.code})` : "Transition failed");
    },
  });

  const commentMutation = useMutation({
    mutationFn: () => {
      if (!taskId) throw new Error("Task is not loaded");
      return addTaskComment(taskId, commentDraft);
    },
    onSuccess: () => {
      setCommentDraft("");
      setError(null);
      void queryClient.invalidateQueries({ queryKey: ["task-comments", taskId] });
    },
    onError: (err: unknown) => {
      setError(err instanceof ApiError ? `${err.message} (${err.code})` : "Failed to add comment");
    },
  });

  const cancelMutation = useMutation({
    mutationFn: (reason: string) => {
      if (!task) throw new Error("Task is not loaded");
      return cancelTask(task.id, reason);
    },
    onSuccess: (updated) => {
      queryClient.setQueryData(["task", taskId], updated);
      setCancelOpen(false);
      setToast(`Card #${updated.number} cancelled`);
      invalidateTaskViews();
    },
  });

  const restoreMutation = useMutation({
    mutationFn: () => {
      if (!task) throw new Error("Task is not loaded");
      return restoreTask(task.id);
    },
    onSuccess: (updated) => {
      queryClient.setQueryData(["task", taskId], updated);
      setToast(`Card #${updated.number} restored`);
      invalidateTaskViews();
    },
    onError: (err: unknown) => {
      setError(err instanceof ApiError ? `${err.message} (${err.code})` : "Failed to restore the card");
    },
  });

  const nameOf = (id: string) => {
    const items = identitiesQuery.data ?? [];
    const found = items.find((identity) => identity.id === id);
    return found ? found.display_name || found.username || id : id;
  };

  if (!taskId) return null;

  const attributes = Object.entries(task?.attributes ?? {});
  const isSaving = saveMutation.isPending || transitionMutation.isPending;

  return (
    <Drawer
      open
      onClose={onClose}
      title={task ? `${task.type_key} #${task.number}` : "Task"}
      widthClassName="max-w-lg"
    >
      {taskQuery.isLoading ? (
        <div className="flex justify-center py-10">
          <Spinner />
        </div>
      ) : !task ? (
        <p className="text-sm text-slate-500">Task not found.</p>
      ) : (
        <div className="space-y-5">
          <div className="flex flex-wrap items-center gap-2">
            <Badge variant="indigo">{task.type_key}</Badge>
            <Badge variant={stateVariant(task.state_key)}>{task.state_key}</Badge>
            {task.priority ? <Badge variant={priorityVariant(task.priority)}>{task.priority}</Badge> : null}
            <span className="text-[10px] text-slate-600">v{task.version}</span>
            {isSaving ? <Spinner className="ml-auto h-4 w-4" /> : null}
          </div>

          {error ? (
            <div className="rounded-md border border-red-900/60 bg-red-950/40 px-3 py-2 text-xs text-red-300">
              {error}
            </div>
          ) : null}

          {task.cancelled_at ? (
            <div className="rounded-md border border-red-900/60 bg-red-950/30 px-3 py-2.5 text-xs text-red-200">
              <div className="flex items-center justify-between gap-2">
                <p className="font-medium">Card cancelled</p>
                <Button
                  size="sm"
                  variant="outline"
                  disabled={restoreMutation.isPending}
                  onClick={() => restoreMutation.mutate()}
                >
                  {restoreMutation.isPending ? "Restoring..." : "Restore card"}
                </Button>
              </div>
              <p className="mt-1 whitespace-pre-wrap text-red-200/90">{task.cancel_reason}</p>
              <p className="mt-1 text-[10px] text-red-400/80">
                {task.cancelled_by ? `${nameOf(task.cancelled_by)} · ` : ""}
                {formatDate(task.cancelled_at)}
                {task.cancelled_from_state ? ` · from ${task.cancelled_from_state}` : ""}
                {task.archived_at ? " · archived" : ""}
              </p>
            </div>
          ) : null}

          <div>
            <p className="mb-1 text-[11px] font-medium uppercase tracking-wide text-slate-500">Title</p>
            {titleDraft === null ? (
              <button
                type="button"
                onClick={() => setTitleDraft(task.title)}
                className="w-full rounded-md border border-transparent px-2 py-1 text-left text-sm text-slate-100 hover:border-slate-700 hover:bg-slate-800/60"
              >
                {task.title}
              </button>
            ) : (
              <div className="flex gap-2">
                <Input
                  value={titleDraft}
                  onChange={(event) => setTitleDraft(event.target.value)}
                  autoFocus
                />
                <Button
                  size="sm"
                  disabled={saveMutation.isPending || titleDraft === task.title}
                  onClick={() => saveMutation.mutate({ title: titleDraft })}
                >
                  Save
                </Button>
                <Button size="sm" variant="ghost" onClick={() => setTitleDraft(null)}>
                  Cancel
                </Button>
              </div>
            )}
          </div>

          <div>
            <p className="mb-1 text-[11px] font-medium uppercase tracking-wide text-slate-500">Description</p>
            {descriptionDraft === null ? (
              <button
                type="button"
                onClick={() => setDescriptionDraft(task.description ?? "")}
                className="w-full rounded-md border border-transparent px-2 py-1 text-left text-sm text-slate-300 hover:border-slate-700 hover:bg-slate-800/60"
              >
                {task.description || "Click to add a description"}
              </button>
            ) : (
              <div className="space-y-2">
                <Textarea
                  rows={5}
                  value={descriptionDraft}
                  onChange={(event) => setDescriptionDraft(event.target.value)}
                  autoFocus
                />
                <div className="flex gap-2">
                  <Button
                    size="sm"
                    disabled={saveMutation.isPending || descriptionDraft === (task.description ?? "")}
                    onClick={() => saveMutation.mutate({ description: descriptionDraft })}
                  >
                    Save
                  </Button>
                  <Button size="sm" variant="ghost" onClick={() => setDescriptionDraft(null)}>
                    Cancel
                  </Button>
                </div>
              </div>
            )}
          </div>

          <div className="grid grid-cols-2 gap-x-4 gap-y-2 text-sm">
            <div>
              <p className="text-[11px] uppercase tracking-wide text-slate-500">Due date</p>
              <p className="mt-0.5 text-slate-200">{formatDate(task.due_date) || "Not set"}</p>
            </div>
            <div>
              <p className="text-[11px] uppercase tracking-wide text-slate-500">Workflow</p>
              <p className="mt-0.5 text-slate-200">
                {task.workflow_key} · v{task.workflow_version ?? "?"}
              </p>
            </div>
            <div>
              <p className="text-[11px] uppercase tracking-wide text-slate-500">Assignees</p>
              <div className="mt-1 flex flex-wrap gap-1.5">
                {(task.assignee_ids ?? []).length === 0 ? (
                  <span className="text-xs text-slate-500">Unassigned</span>
                ) : (
                  (task.assignee_ids ?? []).map((id) => (
                    <span
                      key={id}
                      title={nameOf(id)}
                      className="inline-flex items-center gap-1 rounded-full border border-slate-700 bg-slate-800 px-1.5 py-0.5 text-xs text-slate-300"
                    >
                      <span className="flex h-4 w-4 items-center justify-center rounded-full bg-indigo-600/40 text-[9px] font-semibold text-indigo-200">
                        {initialsOf(nameOf(id))}
                      </span>
                      <span className="max-w-24 truncate">{nameOf(id)}</span>
                    </span>
                  ))
                )}
              </div>
            </div>
            <div>
              <p className="text-[11px] uppercase tracking-wide text-slate-500">Tags</p>
              <div className="mt-1 flex flex-wrap gap-1">
                {(task.tags ?? []).length === 0 ? (
                  <span className="text-xs text-slate-500">None</span>
                ) : (
                  (task.tags ?? []).map((tag) => (
                    <Badge key={tag} variant="slate">
                      {tag}
                    </Badge>
                  ))
                )}
              </div>
            </div>
          </div>

          {attributes.length > 0 ? (
            <div>
              <p className="mb-1.5 text-[11px] font-medium uppercase tracking-wide text-slate-500">Attributes</p>
              <div className="divide-y divide-slate-800 rounded-md border border-slate-800">
                {attributes.map(([key, value]) => (
                  <div key={key} className="flex items-start justify-between gap-3 px-3 py-1.5 text-xs">
                    <span className="text-slate-500">{key}</span>
                    <span className="max-w-56 break-all text-right text-slate-200">
                      {typeof value === "string" ? value : JSON.stringify(value)}
                    </span>
                  </div>
                ))}
              </div>
            </div>
          ) : null}

          <div>
            <p className="mb-1.5 text-[11px] font-medium uppercase tracking-wide text-slate-500">Workflow actions</p>
            {transitionsQuery.isLoading ? (
              <Spinner className="h-4 w-4" />
            ) : (transitionsQuery.data ?? []).length === 0 ? (
              <p className="text-xs text-slate-500">No transitions available from this state.</p>
            ) : (
              <div className="flex flex-wrap gap-2">
                {(transitionsQuery.data ?? []).map((transition) => (
                  <Button
                    key={transition.key}
                    size="sm"
                    variant="outline"
                    disabled={transitionMutation.isPending}
                    onClick={() => transitionMutation.mutate(transition.key)}
                    title={transition.description || `Move to ${transition.to}`}
                  >
                    {transition.label || transition.key}
                  </Button>
                ))}
                {!task.cancelled_at ? (
                  <Button
                    size="sm"
                    variant="destructive"
                    disabled={cancelMutation.isPending}
                    onClick={() => setCancelOpen(true)}
                  >
                    Cancel card
                  </Button>
                ) : null}
              </div>
            )}
          </div>

          <div>
            <p className="mb-1.5 text-[11px] font-medium uppercase tracking-wide text-slate-500">Comments</p>
            <div className="space-y-2">
              {(commentsQuery.data ?? []).map((comment) => (
                <div key={comment.id} className="rounded-md border border-slate-800 bg-slate-900/70 px-3 py-2">
                  <p className="text-[10px] text-slate-500">
                    {nameOf(comment.author_id)} · {formatDate(comment.created_at)}
                    {comment.internal ? " · internal" : ""}
                  </p>
                  <p className="mt-1 whitespace-pre-wrap text-xs text-slate-200">{comment.body}</p>
                </div>
              ))}
              {(commentsQuery.data ?? []).length === 0 && !commentsQuery.isLoading ? (
                <p className="text-xs text-slate-500">No comments yet.</p>
              ) : null}
            </div>
            <div className="mt-3 space-y-2">
              <Textarea
                rows={2}
                value={commentDraft}
                onChange={(event) => setCommentDraft(event.target.value)}
                placeholder="Write a comment..."
              />
              <Button
                size="sm"
                disabled={!commentDraft.trim() || commentMutation.isPending}
                onClick={() => commentMutation.mutate()}
                className="min-w-24"
              >
                {commentMutation.isPending ? "Posting..." : "Comment"}
              </Button>
            </div>
          </div>

          <p className="text-[10px] text-slate-600">
            Last updated {formatDate(task.updated_at)} · {loadedTaskId}
          </p>

          <CancelTaskDialog
            open={cancelOpen}
            cardLabel={`#${task.number} ${task.title}`}
            pending={cancelMutation.isPending}
            error={
              cancelMutation.error instanceof ApiError
                ? cancelMutation.error.message
                : cancelMutation.error
                  ? "Could not cancel the card"
                  : null
            }
            onClose={() => {
              if (!cancelMutation.isPending) {
                setCancelOpen(false);
                cancelMutation.reset();
              }
            }}
            onConfirm={(reason) => cancelMutation.mutate(reason)}
          />
          {toast ? <Toast message={toast} kind="success" onDismiss={() => setToast(null)} /> : null}
        </div>
      )}
    </Drawer>
  );
}
