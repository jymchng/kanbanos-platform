import { Suspense, lazy, useCallback, useEffect, useMemo, useState } from "react";
import { Link } from "react-router-dom";
import { useInfiniteQuery, useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import {
  ApiError,
  cancelTask,
  getTask,
  getTaskEngagement,
  getTaskTransitions,
  listIdentitiesByIds,
  listTasks,
  listTaskComments,
  listTaskReactions,
  listTaskHistory,
  reopenTask,
  revertTaskState,
  Milestone,
  Task,
  WorkflowTransition,
  transitionTask,
  toggleTaskReaction,
  assignTaskMilestone,
  listMilestones,
  unassignTaskMilestone,
  unwatchTask,
  unvoteTask,
  updateTask,
  voteTask,
  watchTask,
  versionConflictDetails,
  VersionConflictDetails,
} from "@/lib/api";
import { AttachmentPanel, useScreenshotUploads } from "./AttachmentUploader";
import { TaskWorklogs } from "./TaskWorklogs";
import { TaskClassification } from "./TaskClassification";
import { Drawer } from "@/components/ui/Drawer";
import { Badge, priorityVariant, stateVariant } from "@/components/ui/Badge";
import { Button } from "@/components/ui/Button";
import { ErrorState } from "@/components/ui/ErrorState";
import { Input } from "@/components/ui/Input";
import { Select } from "@/components/ui/Select";
import { Skeleton, SkeletonList, SkeletonText } from "@/components/ui/Skeleton";
import { Tabs } from "@/components/ui/Tabs";
import { Textarea } from "@/components/ui/Textarea";
import { useToast } from "@/components/feedback/Toast";
import { formatDate, formatDateTime, formatNumber, formatRelative, initialsOf, shortId } from "@/lib/format";
import { recordRecentTask } from "@/lib/recentTasks";
const TaskThread = lazy(() => import("./TaskThread").then((module) => ({ default: module.TaskThread })));
import { TaskDependencies } from "./TaskDependencies";
import { CancelTaskDialog } from "./CancelTaskDialog";
import { ReopenTaskDialog } from "./ReopenTaskDialog";
import { ReactionBar } from "./ReactionBar";
import { TransitionDialog } from "./TransitionDialog";
import { RevertTaskDialog } from "./RevertTaskDialog";
import type { TimelineEntry } from "./taskDetailHelpers";
import { VersionConflictDialog } from "./VersionConflictDialog";
const HandoffTimeline = lazy(() =>
  import("./HandoffTimeline").then((module) => ({ default: module.HandoffTimeline })),
);
import { useTaskHandoffs, useTaskReviews } from "./useTaskCollaboration";
import { verdictVariant, flattenCommentPages, referencedIdentityIds } from "./taskDetailHelpers";

// The activity timeline is only rendered on its tab, so keep it out of the
// drawer's initial chunk as well.
const TaskActivity = lazy(() => import("./TaskActivity").then((module) => ({ default: module.TaskActivity })));
const TaskTimeline = lazy(() => import("./TaskTimeline").then((module) => ({ default: module.TaskTimeline })));

/** Page size for the thread and timeline; bounded regardless of history size. */
const THREAD_PAGE_SIZE = 20;
const TIMELINE_PAGE_SIZE = 30;

function errorText(error: unknown, fallback: string): string {
  if (error instanceof ApiError) return `${error.message} (${error.code})`;
  if (error instanceof Error && error.message) return error.message;
  return fallback;
}

export interface TaskDrawerProps {
  taskId: string | null;
  onClose: () => void;
}

export default function TaskDrawer({ taskId, onClose }: TaskDrawerProps) {
  const queryClient = useQueryClient();
  const toast = useToast();
  const [titleDraft, setTitleDraft] = useState<string | null>(null);
  const [descriptionDraft, setDescriptionDraft] = useState<string | null>(null);
  const [transitionDialog, setTransitionDialog] = useState<WorkflowTransition | null>(null);
  const [transitionError, setTransitionError] = useState<string | null>(null);
  const [tab, setTab] = useState("details");
  const [cancelOpen, setCancelOpen] = useState(false);
  const screenshotUploads = useScreenshotUploads(taskId);
  const [reopenOpen, setReopenOpen] = useState(false);
  const [revertTarget, setRevertTarget] = useState<TimelineEntry | null>(null);
  const [conflict, setConflict] = useState<VersionConflictDetails | null>(null);
  const [conflictOpen, setConflictOpen] = useState(false);

  const taskQuery = useQuery({
    queryKey: ["task", taskId],
    queryFn: ({ signal }) => getTask(taskId as string, signal),
    enabled: !!taskId,
  });
  // Opening a task is what feeds the command palette's recent list.
  const openedTask = taskQuery.data;
  useEffect(() => {
    if (!openedTask) return;
    recordRecentTask(openedTask.workspace_id, {
      id: openedTask.id,
      number: openedTask.number,
      title: openedTask.title,
      stateKey: openedTask.state_key,
    });
  }, [openedTask]);
  const engagementQuery = useQuery({
    queryKey: ["task-engagement", taskId],
    queryFn: ({ signal }) => getTaskEngagement(taskId as string, signal),
    enabled: !!taskId,
  });
  const engagement = engagementQuery.data;
  const watchMutation = useMutation({
    mutationFn: (watching: boolean) =>
      watching ? unwatchTask(taskId as string) : watchTask(taskId as string),
    onSuccess: (data) => queryClient.setQueryData(["task-engagement", taskId], data),
    onError: (error: unknown) =>
      toast({ variant: "error", title: "Could not change watching", description: errorText(error, "Watch failed") }),
  });
  const voteMutation = useMutation({
    mutationFn: (voted: boolean) => (voted ? unvoteTask(taskId as string) : voteTask(taskId as string)),
    onSuccess: (data) => queryClient.setQueryData(["task-engagement", taskId], data),
    onError: (error: unknown) =>
      toast({ variant: "error", title: "Could not change vote", description: errorText(error, "Vote failed") }),
  });

  const transitionsQuery = useQuery({
    queryKey: ["task-transitions", taskId],
    queryFn: ({ signal }) => getTaskTransitions(taskId as string, signal),
    enabled: !!taskId,
  });
  // Reciprocal side of a duplicate link: cards folded into this one.
  const duplicatesQuery = useQuery({
    queryKey: ["task-duplicates", taskId],
    queryFn: ({ signal }) => listTasks({ duplicate_of: taskId as string, limit: 5 }, signal),
    enabled: !!taskId,
  });
  // The thread and timeline are lazy and cursor-paginated: opening the drawer
  // never downloads the full discussion or history.
  const commentsQuery = useInfiniteQuery({
    queryKey: ["task-comments", taskId],
    queryFn: ({ pageParam, signal }) =>
      listTaskComments(taskId as string, {
        limit: THREAD_PAGE_SIZE,
        cursor: pageParam as string | null,
      }, signal),
    initialPageParam: null as string | null,
    getNextPageParam: (lastPage) => (lastPage.hasMore ? lastPage.nextCursor : undefined),
    enabled: !!taskId && (tab === "thread" || tab === "activity"),
  });
  const historyQuery = useInfiniteQuery({
    queryKey: ["task-history", taskId],
    queryFn: ({ pageParam, signal }) =>
      listTaskHistory(taskId as string, {
        limit: TIMELINE_PAGE_SIZE,
        cursor: pageParam as string | null,
      }, signal),
    initialPageParam: null as string | null,
    getNextPageParam: (lastPage) => (lastPage.hasMore ? lastPage.nextCursor : undefined),
    // The timeline is lazy-mounted on its tab; do not fetch history until then.
    enabled: !!taskId && tab === "activity",
  });
  // Review and handoff data are lazy: reviews load with the Details tab, the
  // handoff timeline only when its own tab opens.
  const reviewsQuery = useTaskReviews(taskId, tab === "details");
  const handoffsQuery = useTaskHandoffs(taskId, tab === "handoffs");
  const reactionsQuery = useQuery({
    queryKey: ["task-reactions", taskId],
    queryFn: () => listTaskReactions(taskId as string),
    enabled: !!taskId,
  });
  const reactionMutation = useMutation({
    mutationFn: (input: { target_type: "task" | "comment"; target_id: string; emoji: string }) =>
      toggleTaskReaction(taskId as string, input),
    onSuccess: (data) => queryClient.setQueryData(["task-reactions", taskId], data),
    onError: () => toast({ variant: "error", title: "Could not update the reaction" }),
  });

  const task = taskQuery.data;
  const milestonesQuery = useQuery({
    queryKey: ["milestones", task?.workspace_id],
    queryFn: ({ signal }) => listMilestones(task!.workspace_id, signal),
    enabled: Boolean(task?.workspace_id),
  });
  const comments = useMemo(() => flattenCommentPages(commentsQuery.data?.pages), [commentsQuery.data?.pages]);
  const history = useMemo(
    () => historyQuery.data?.pages.flatMap((page) => page.items) ?? [],
    [historyQuery.data?.pages],
  );

  // Only the identities this drawer can actually name are resolved; the full
  // directory is never downloaded here.
  const identityIds = useMemo(
    () =>
      referencedIdentityIds({
        task,
        comments,
        reviews: reviewsQuery.data,
        handoffs: handoffsQuery.data,
      }),
    [task, comments, reviewsQuery.data, handoffsQuery.data],
  );
  const identitiesQuery = useQuery({
    queryKey: ["identities-by-ids", identityIds],
    queryFn: ({ signal }) => listIdentitiesByIds(identityIds, signal),
    enabled: identityIds.length > 0,
    staleTime: 5 * 60_000,
  });

  const loadMoreComments = useCallback(() => {
    if (commentsQuery.hasNextPage && !commentsQuery.isFetchingNextPage) void commentsQuery.fetchNextPage();
  }, [commentsQuery.hasNextPage, commentsQuery.isFetchingNextPage, commentsQuery.fetchNextPage]);

  const loadMoreActivity = useCallback(() => {
    if (historyQuery.hasNextPage && !historyQuery.isFetchingNextPage) void historyQuery.fetchNextPage();
    else if (commentsQuery.hasNextPage && !commentsQuery.isFetchingNextPage) void commentsQuery.fetchNextPage();
  }, [
    historyQuery.hasNextPage,
    historyQuery.isFetchingNextPage,
    historyQuery.fetchNextPage,
    commentsQuery.hasNextPage,
    commentsQuery.isFetchingNextPage,
    commentsQuery.fetchNextPage,
  ]);

  useEffect(() => {
    setTitleDraft(null);
    setDescriptionDraft(null);
    setTab("details");
  }, [taskId]);

  const nameById = useMemo(() => {
    const map = new Map<string, string>();
    for (const identity of identitiesQuery.data ?? []) {
      map.set(identity.id, identity.display_name || identity.username || identity.id);
    }
    return map;
  }, [identitiesQuery.data]);
  const nameOf = useCallback((identityId: string) => nameById.get(identityId) ?? identityId, [nameById]);

  // Board/state changes refresh the task and its transition list, never the
  // thread or timeline: those are paginated caches updated incrementally by
  // their own optimistic mutations. Unrelated board events only invalidate the
  // board snapshot (see BoardPage), so the drawer is not refetched by them.
  const invalidateTaskCore = useCallback(() => {
    void queryClient.invalidateQueries({ queryKey: ["task", taskId] });
    void queryClient.invalidateQueries({ queryKey: ["task-transitions", taskId] });
  }, [queryClient, taskId]);

  const invalidateBoard = useCallback(() => {
    void queryClient.invalidateQueries({ queryKey: ["board-snapshot"] });
    void queryClient.invalidateQueries({ queryKey: ["tasks"] });
  }, [queryClient]);

  const invalidateHistory = useCallback(() => {
    void queryClient.invalidateQueries({ queryKey: ["task-history", taskId] });
  }, [queryClient, taskId]);

  const revertMutation = useMutation({
    mutationFn: (input: { history_id: string; expected_version: number; reason: string }) =>
      revertTaskState(taskId as string, input),
    onSuccess: (updated) => {
      queryClient.setQueryData(["task", taskId], updated);
      invalidateTaskCore();
      invalidateHistory();
      invalidateBoard();
      setRevertTarget(null);
      toast({ variant: "success", title: "Card reverted" });
    },
  });

  const saveMutation = useMutation({
    mutationFn: (input: { title?: string; description?: string }) => {
      if (!task) throw new Error("Task is not loaded");
      return updateTask(task.id, input, task.version);
    },
    onSuccess: (updated) => {
      queryClient.setQueryData(["task", taskId], updated);
      invalidateTaskCore();
      // The board card carries the version the calendar sends.
      invalidateBoard();
      setTitleDraft(null);
      setDescriptionDraft(null);
      toast({ variant: "success", title: "Task updated" });
    },
    onError: (error: unknown) => {
      if (error instanceof ApiError && error.code === "concurrency_conflict") {
        // Show the structured diff instead of silently reloading: the user
        // chooses whether to reload or re-apply on top of the new version.
        setConflict(versionConflictDetails(error));
        setConflictOpen(true);
        return;
      }
      toast({ variant: "error", title: "Could not save task", description: errorText(error, "Save failed") });
    },
  });

  // Re-apply the pending draft on top of the version the server holds now.
  // It re-reads the task first so the write carries the fresh version.
  const reapplyMutation = useMutation({
    mutationFn: async () => {
      if (!taskId) throw new Error("Task is not loaded");
      const draft: { title?: string; description?: string } = {};
      if (titleDraft !== null) draft.title = titleDraft;
      if (descriptionDraft !== null) draft.description = descriptionDraft;
      const latest = await getTask(taskId);
      return updateTask(latest.id, draft, latest.version);
    },
    onSuccess: (updated) => {
      queryClient.setQueryData(["task", taskId], updated);
      invalidateTaskCore();
      invalidateBoard();
      setTitleDraft(null);
      setDescriptionDraft(null);
      setConflictOpen(false);
      setConflict(null);
      toast({ variant: "success", title: "Edit re-applied on the latest version" });
    },
    onError: (error: unknown) => {
      const latestConflict = versionConflictDetails(error);
      if (latestConflict) {
        // The card moved again while re-applying: keep the dialog with the
        // newer diff rather than dropping the draft.
        setConflict(latestConflict);
        return;
      }
      toast({ variant: "error", title: "Could not re-apply the edit", description: errorText(error, "Save failed") });
    },
  });

  const reloadLatest = useCallback(async () => {
    if (!taskId) return;
    try {
      const latest = await getTask(taskId);
      queryClient.setQueryData(["task", taskId], latest);
      setConflictOpen(false);
      setConflict(null);
      toast({
        variant: "success",
        title: "Latest version loaded",
        description: "Your draft is kept. Check it, then save again.",
      });
    } catch (error) {
      toast({ variant: "error", title: "Could not reload the card", description: errorText(error, "Reload failed") });
    }
  }, [queryClient, taskId, toast]);

  const [resolutionFor, setResolutionFor] = useState<WorkflowTransition | null>(null);
  const [resolution, setResolution] = useState("completed");
  const [duplicateOf, setDuplicateOf] = useState("");
  const transitionMutation = useMutation({
    mutationFn: (input: {
      key: string;
      resolution?: string;
      duplicateOfTaskId?: string;
      attributes?: Record<string, unknown>;
    }) => {
      if (!task) throw new Error("Task is not loaded");
      return transitionTask(task.id, input.key, undefined, input.attributes, undefined, {
        resolution: input.resolution,
        duplicateOfTaskId: input.duplicateOfTaskId,
      });
    },
    onSuccess: (updated: Task) => {
      setResolutionFor(null);
      setDuplicateOf("");
      queryClient.setQueryData(["task", taskId], updated);
      toast({ variant: "success", title: `Moved to ${updated.state_key}` });
      setTransitionDialog(null);
      setTransitionError(null);
      invalidateTaskCore();
      invalidateHistory();
      invalidateBoard();
    },
    onError: (error: unknown) => {
      setTransitionError(errorText(error, "Transition failed"));
      toast({ variant: "error", title: "Transition failed", description: errorText(error, "Transition failed") });
    },
  });

  const milestoneMutation = useMutation({
    mutationFn: (milestoneId: string) => {
      if (!task) throw new Error("Task is not loaded");
      return milestoneId
        ? assignTaskMilestone(milestoneId, task.id)
        : unassignTaskMilestone(task.milestone_id ?? "", task.id);
    },
    onSuccess: (updated: Task) => {
      queryClient.setQueryData(["task", taskId], updated);
      void queryClient.invalidateQueries({ queryKey: ["milestones"] });
      toast({ variant: "success", title: updated.milestone_id ? "Milestone assigned" : "Milestone removed" });
    },
    onError: (error: unknown) => {
      toast({ variant: "error", title: "Could not change the milestone", description: errorText(error, "Milestone update failed") });
    },
  });

  const cancelMutation = useMutation({
    mutationFn: (reason: string) => {
      if (!task) throw new Error("Task is not loaded");
      return cancelTask(task.id, reason);
    },
    onSuccess: (updated: Task) => {
      queryClient.setQueryData(["task", taskId], updated);
      setCancelOpen(false);
      toast({ variant: "success", title: `Card #${updated.number} cancelled` });
      invalidateTaskCore();
      invalidateHistory();
      invalidateBoard();
    },
    onError: (error: unknown) => {
      toast({ variant: "error", title: "Could not cancel the card", description: errorText(error, "Cancel failed") });
    },
  });

  const reopenMutation = useMutation({
    mutationFn: (note: string) => {
      if (!task) throw new Error("Task is not loaded");
      return reopenTask(task.id, note);
    },
    onSuccess: (updated: Task) => {
      queryClient.setQueryData(["task", taskId], updated);
      setReopenOpen(false);
      toast({ variant: "success", title: `Card #${updated.number} reopened` });
      invalidateTaskCore();
      invalidateHistory();
      invalidateBoard();
    },
    onError: (error: unknown) => {
      toast({ variant: "error", title: "Could not reopen the card", description: errorText(error, "Reopen failed") });
    },
  });

  if (!taskId) return null;

  const attributes = Object.entries(task?.attributes ?? {});
  const reviews = reviewsQuery.data ?? [];
  const handoffs = handoffsQuery.data ?? [];
  const isSaving = saveMutation.isPending || transitionMutation.isPending;

  const threadCount = comments.length
    ? ` (${formatNumber(comments.length)}${commentsQuery.hasNextPage ? "+" : ""})`
    : "";
  const activityCount =
    history.length + comments.length
      ? ` (${formatNumber(history.length + comments.length)}${historyQuery.hasNextPage || commentsQuery.hasNextPage ? "+" : ""})`
      : "";
  const handoffCount = handoffs.length ? ` (${formatNumber(handoffs.length)})` : "";
  const tabItems = [
    { key: "details", label: "Details" },
    { key: "handoffs", label: `Handoffs${handoffCount}` },
    { key: "thread", label: `Thread${threadCount}` },
    { key: "activity", label: `Activity${activityCount}` },
    { key: "timeline", label: "Timeline" },
  ];

  return (
    <Drawer
      open
      onClose={onClose}
      title={task ? `${task.type_key} #${task.number}` : "Task"}
      widthClassName="max-w-2xl"
    >
      {taskQuery.isLoading ? (
        <div className="space-y-4">
          <Skeleton className="h-5 w-1/2" />
          <SkeletonText lines={2} />
          <Skeleton className="h-24 w-full" />
          <SkeletonText lines={4} />
        </div>
      ) : taskQuery.isError || !task ? (
        <ErrorState
          title="Could not load this task"
          description={errorText(taskQuery.error, "The task may have been deleted or you may lack access.")}
          onRetry={() => void taskQuery.refetch()}
        />
      ) : (
        <div className="space-y-4">
          <div className="flex flex-wrap items-center gap-2">
            <Badge variant="indigo">{task.type_key}</Badge>
            <Badge variant={stateVariant(task.state_key)}>{task.state_key}</Badge>
            {task.cancelled_at ? (
              <Badge variant="red" title={task.cancel_reason}>
                cancelled
              </Badge>
            ) : null}
            {task.priority ? <Badge variant={priorityVariant(task.priority)}>{task.priority}</Badge> : null}
            {task.blocked ? <Badge variant="amber">blocked</Badge> : null}
            <span className="text-[10px] text-slate-500">v{task.version}</span>
            {engagement ? (
              <>
                <Button
                  size="sm"
                  variant={engagement.watching ? "secondary" : "ghost"}
                  disabled={watchMutation.isPending}
                  onClick={() => watchMutation.mutate(engagement.watching)}
                >
                  {engagement.watching ? "Watching" : "Watch"} · {formatNumber(engagement.watcher_ids.length)}
                </Button>
                <Button
                  size="sm"
                  variant={engagement.voted ? "secondary" : "ghost"}
                  disabled={voteMutation.isPending}
                  onClick={() => voteMutation.mutate(engagement.voted)}
                >
                  {engagement.voted ? "Voted" : "Vote"} · {formatNumber(engagement.vote_count)}
                </Button>
              </>
            ) : null}
            <span className="ml-auto text-[10px] text-slate-500">updated {formatRelative(task.updated_at)}</span>
          </div>

          {task.cancelled_at ? (
            <div className="rounded-md border border-red-900/60 bg-red-950/30 px-3 py-2.5 text-xs text-red-200">
              <div className="flex items-center justify-between gap-2">
                <p className="font-medium">Card cancelled</p>
                <Button
                  size="sm"
                  variant="outline"
                  disabled={reopenMutation.isPending}
                  onClick={() => setReopenOpen(true)}
                >
                  {reopenMutation.isPending ? "Reopening..." : "Reopen card"}
                </Button>
              </div>
              <p className="mt-1 whitespace-pre-wrap break-words text-red-200/90">{task.cancel_reason}</p>
              <p className="mt-1 text-[10px] text-red-400/80">
                {task.cancelled_by ? `${nameOf(task.cancelled_by)} · ` : ""}
                {formatDateTime(task.cancelled_at)}
                {task.cancelled_from_state ? ` · from ${task.cancelled_from_state}` : ""}
                {task.archived_at ? " · archived" : ""}
              </p>
            </div>
          ) : null}

          <Tabs items={tabItems} value={tab} onChange={setTab} />

          {tab === "details" ? (
            <div className="space-y-5">
              <div>
                <p className="mb-1 font-mono text-[10px] font-bold uppercase tracking-label text-slate-500">Title</p>
                {titleDraft === null ? (
                  <button
                    type="button"
                    onClick={() => setTitleDraft(task.title)}
                    className="w-full rounded-md border border-transparent px-2 py-1 text-left text-sm text-slate-100 break-words [overflow-wrap:anywhere] hover:border-slate-700 hover:bg-slate-800/60"
                  >
                    <span dir="auto">{task.title}</span>
                  </button>
                ) : (
                  <div className="flex gap-2">
                    <Input value={titleDraft} onChange={(event) => setTitleDraft(event.target.value)} autoFocus />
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
                <p className="mb-1 font-mono text-[10px] font-bold uppercase tracking-label text-slate-500">Description</p>
                {descriptionDraft === null ? (
                  <button
                    type="button"
                    onClick={() => setDescriptionDraft(task.description ?? "")}
                    className="w-full rounded-md border border-transparent px-2 py-1 text-left text-sm text-slate-300 break-words [overflow-wrap:anywhere] hover:border-slate-700 hover:bg-slate-800/60"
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

              <dl className="grid grid-cols-1 gap-x-4 gap-y-3 text-sm sm:grid-cols-2">
                <Fact label="Due date" value={formatDate(task.due_date) || "Not set"} />
                <Fact label="Start date" value={formatDate(task.start_date) || "Not set"} />
                <Fact label="Workflow" value={`${task.workflow_key} · v${task.workflow_version ?? "?"}`} />
                <Fact label="Board" value={task.board_id ? shortId(task.board_id) : "None"} />
                <Fact label="Hierarchy node" value={task.node_id ? shortId(task.node_id) : "None"} />
                <Fact label="Parent task" value={task.parent_id ? shortId(task.parent_id) : "None"} />
                <Fact label="Reporter" value={task.reporter_id ? nameOf(task.reporter_id) : "None"} />
                <Fact label="Creator" value={task.creator_id ? nameOf(task.creator_id) : "None"} />
                <Fact
                  label="Estimate"
                  value={task.estimate_minutes ? `${formatNumber(task.estimate_minutes)} min` : "Not set"}
                />
                <Fact
                  label="Actual"
                  value={task.actual_minutes ? `${formatNumber(task.actual_minutes)} min` : "Not set"}
                />
                <Fact label="Created" value={formatDateTime(task.created_at)} />
                <Fact label="Updated" value={formatDateTime(task.updated_at)} />
              </dl>

              {task.resolution || task.duplicate_of_task_id ? (
                <div className="flex flex-wrap items-center gap-2 text-sm">
                  {task.resolution ? (
                    <Badge variant="green" className="normal-case">
                      Closed: {task.resolution.replace("_", " ")}
                    </Badge>
                  ) : null}
                  {task.duplicate_of_task_id ? (
                    <Link
                      className="text-indigo-300 underline decoration-indigo-800 hover:text-indigo-200"
                      to={`/workspaces/${task.workspace_id}/tasks?task=${task.duplicate_of_task_id}`}
                    >
                      Duplicate of {shortId(task.duplicate_of_task_id)}
                    </Link>
                  ) : null}
                </div>
              ) : null}

              {(duplicatesQuery.data?.items ?? []).length > 0 ? (
                <div className="flex flex-wrap items-center gap-1 text-xs text-slate-400">
                  Duplicates:
                  {(duplicatesQuery.data?.items ?? []).map((duplicate) => (
                    <Link
                      key={duplicate.id}
                      className="text-indigo-300 underline decoration-indigo-800 hover:text-indigo-200"
                      to={`/workspaces/${duplicate.workspace_id}/tasks?task=${duplicate.id}`}
                    >
                      #{duplicate.number}
                    </Link>
                  ))}
                </div>
              ) : null}

              <div className="grid grid-cols-1 gap-4 sm:grid-cols-2">
                <div>
                  <p className="text-[10px] uppercase tracking-wide text-slate-500">Assignees</p>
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
                  <p className="text-[10px] uppercase tracking-wide text-slate-500">Tags</p>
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

              <div>
                <p className="mb-1.5 font-mono text-[10px] font-bold uppercase tracking-label text-slate-500">
                  Reactions
                </p>
                <ReactionBar
                  reactions={reactionsQuery.data ?? []}
                  targetType="task"
                  targetId={task.id}
                  onToggle={(target_type, target_id, emoji) =>
                    reactionMutation.mutate({ target_type, target_id, emoji })
                  }
                />
              </div>

              <div>
                <p className="mb-1.5 font-mono text-[10px] font-bold uppercase tracking-label text-slate-500">
                  Watchers
                </p>
                {engagement && engagement.watcher_ids.length > 0 ? (
                  <div className="flex flex-wrap gap-1">
                    {engagement.watcher_ids.map((id) => (
                      <Badge key={id} variant="slate">
                        {nameOf(id)}
                      </Badge>
                    ))}
                  </div>
                ) : (
                  <span className="text-xs text-slate-500">Nobody is watching this card.</span>
                )}
              </div>

              {attributes.length > 0 ? (
                <div>
                  <p className="mb-1.5 font-mono text-[10px] font-bold uppercase tracking-label text-slate-500">
                    Attributes
                  </p>
                  <div className="divide-y divide-slate-800 rounded-md border border-slate-800">
                    {attributes.map(([key, value]) => (
                      <div key={key} className="flex items-start justify-between gap-3 px-3 py-1.5 text-xs">
                        <span className="min-w-0 break-words text-slate-500">{key}</span>
                        <span className="min-w-0 max-w-56 break-all text-right text-slate-200">
                          {typeof value === "string" ? value : JSON.stringify(value)}
                        </span>
                      </div>
                    ))}
                  </div>
                </div>
              ) : null}

              <TaskWorklogs taskId={task.id} />

              <div>
                <p className="text-[10px] uppercase tracking-wide text-slate-500">Milestone</p>
                <Select
                  aria-label="Milestone"
                  className="mt-1 w-full sm:w-64"
                  value={task.milestone_id ?? ""}
                  disabled={milestoneMutation.isPending}
                  onChange={(event) => milestoneMutation.mutate(event.target.value)}
                >
                  <option value="">No milestone</option>
                  {(milestonesQuery.data ?? []).map((milestone: Milestone) => (
                    <option key={milestone.id} value={milestone.id}>
                      {milestone.name}
                      {milestone.version ? ` (${milestone.version})` : ""}
                    </option>
                  ))}
                </Select>
              </div>
              <TaskClassification task={task} />

              <AttachmentPanel taskId={task.id} uploads={screenshotUploads} />

              <TaskDependencies task={task} />

              <div>
                <p className="mb-1.5 font-mono text-[10px] font-bold uppercase tracking-label text-slate-500">
                  Workflow actions
                </p>
                {transitionsQuery.isLoading ? (
                  <Skeleton className="h-8 w-48" />
                ) : (
                  <div className="flex flex-wrap items-center gap-2">
                    {(transitionsQuery.data ?? []).map((transition) => (
                      <Button
                        key={transition.key}
                        size="sm"
                        variant="outline"
                        disabled={isSaving}
                        onClick={() => {
                          if (transition.key === "reopen") {
                            setReopenOpen(true);
                            return;
                          }
                          if (transition.to_terminal) {
                            setResolutionFor(transition);
                            setResolution(transition.require_resolution ? "" : "completed");
                            return;
                          }
                          if ((transition.required_fields ?? []).length > 0) {
                            setTransitionError(null);
                            setTransitionDialog(transition);
                            return;
                          }
                          transitionMutation.mutate({ key: transition.key });
                        }}
                        title={transition.description || `Move to ${transition.to}`}
                      >
                        {transition.label || transition.key}
                      </Button>
                    ))}
                    {(transitionsQuery.data ?? []).length === 0 ? (
                      <p className="text-xs text-slate-500">No transitions available from this state.</p>
                    ) : null}
                    {resolutionFor ? (
                      <div className="basis-full space-y-2 rounded border border-slate-800 bg-slate-950/60 p-2">
                        <p className="text-[11px] text-slate-400">
                          Closing this card with “{resolutionFor.label || resolutionFor.key}”.
                        </p>
                        <Select
                          aria-label="Resolution"
                          value={resolution}
                          onChange={(event) => setResolution(event.target.value)}
                        >
                          <option value="">Choose a resolution…</option>
                          <option value="completed">Completed</option>
                          <option value="duplicate">Duplicate</option>
                          <option value="wont_do">Won’t do</option>
                          <option value="cancelled">Cancelled</option>
                        </Select>
                        {resolution === "duplicate" || resolutionFor.require_duplicate_of ? (
                          <Input
                            aria-label="Duplicate of task id"
                            placeholder="Original task id"
                            value={duplicateOf}
                            onChange={(event) => setDuplicateOf(event.target.value)}
                          />
                        ) : null}
                        <div className="flex gap-2">
                          <Button
                            size="sm"
                            disabled={
                              transitionMutation.isPending ||
                              (resolutionFor.require_resolution && !resolution) ||
                              ((resolution === "duplicate" || resolutionFor.require_duplicate_of) && !duplicateOf.trim())
                            }
                            onClick={() =>
                              transitionMutation.mutate({
                                key: resolutionFor.key,
                                resolution,
                                duplicateOfTaskId: duplicateOf.trim() || undefined,
                              })
                            }
                          >
                            Confirm
                          </Button>
                          <Button size="sm" variant="ghost" onClick={() => setResolutionFor(null)}>
                            Cancel
                          </Button>
                        </div>
                      </div>
                    ) : null}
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

              <section aria-labelledby="task-reviews-heading">
                <div className="mb-1.5 flex flex-wrap items-center gap-2">
                  <p
                    id="task-reviews-heading"
                    className="font-mono text-[10px] font-bold uppercase tracking-label text-slate-500"
                  >
                    Reviews
                  </p>
                  {task.reviews && task.reviews.total > 0 ? (
                    <span className="text-[10px] text-slate-500">
                      {formatNumber(task.reviews.approved)} approved · {formatNumber(task.reviews.pending)} pending ·{" "}
                      {formatNumber(task.reviews.changes_requested)} changes requested
                    </span>
                  ) : null}
                </div>
                {reviewsQuery.isLoading ? (
                  <SkeletonList rows={2} />
                ) : reviewsQuery.isError ? (
                  <ErrorState
                    className="py-4"
                    title="Could not load reviews"
                    description={errorText(reviewsQuery.error, "The review list is unavailable right now.")}
                    onRetry={() => void reviewsQuery.refetch()}
                  />
                ) : reviews.length === 0 ? (
                  <p className="text-xs text-slate-500">No review verdicts yet.</p>
                ) : (
                  <div className="space-y-2">
                    {reviews.map((review) => {
                      const decided = review.decided_at ?? review.requested_at;
                      return (
                        <div key={review.id} className="rounded-md border border-slate-800 bg-slate-900/70 px-3 py-2">
                          <div className="flex flex-wrap items-center gap-2">
                            <Badge variant={verdictVariant(review.verdict ?? review.status)}>
                              {review.status === "pending" ? "pending" : (review.verdict ?? review.status ?? "review")}
                            </Badge>
                            {review.reviewer_id ? (
                              <span className="text-xs text-slate-300">{nameOf(review.reviewer_id)}</span>
                            ) : null}
                            {review.status === "pending" && review.requested_by ? (
                              <span className="text-[10px] text-slate-500">
                                requested by {nameOf(review.requested_by)}
                              </span>
                            ) : null}
                            {decided ? (
                              <span className="ml-auto text-[10px] text-slate-500">{formatRelative(decided)}</span>
                            ) : null}
                          </div>
                          {review.summary || review.note ? (
                            <p className="mt-1 whitespace-pre-wrap break-words text-xs text-slate-300 [overflow-wrap:anywhere]">
                              {review.summary || review.note}
                            </p>
                          ) : null}
                        </div>
                      );
                    })}
                  </div>
                )}
              </section>

              <p className="text-[10px] text-slate-500">
                Task {task.id} · last updated {formatDateTime(task.updated_at)}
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

              <ReopenTaskDialog
                open={reopenOpen}
                cardLabel={`#${task.number} ${task.title}`}
                cancelReason={task.cancel_reason}
                pending={reopenMutation.isPending}
                error={
                  reopenMutation.error instanceof ApiError
                    ? reopenMutation.error.message
                    : reopenMutation.error
                      ? "Could not reopen the card"
                      : null
                }
                onClose={() => {
                  if (!reopenMutation.isPending) {
                    setReopenOpen(false);
                    reopenMutation.reset();
                  }
                }}
                onConfirm={(note) => reopenMutation.mutate(note)}
              />

              <TransitionDialog
                task={task ?? null}
                transition={transitionDialog}
                pending={transitionMutation.isPending}
                error={transitionError}
                onClose={() => { setTransitionDialog(null); setTransitionError(null); }}
                onSubmit={(attributes) =>
                  transitionDialog && transitionMutation.mutate({ key: transitionDialog.key, attributes })
                }
              />

              <RevertTaskDialog
                open={revertTarget !== null}
                cardLabel={`#${task.number} ${task.title}`}
                fromState={task.state_key}
                toState={revertTarget?.fromState ?? ""}
                expectedVersion={task.version}
                pending={revertMutation.isPending}
                error={
                  revertMutation.error instanceof ApiError
                    ? revertMutation.error.message
                    : revertMutation.error
                      ? "Could not revert the card"
                      : null
                }
                onClose={() => {
                  if (!revertMutation.isPending) {
                    setRevertTarget(null);
                    revertMutation.reset();
                  }
                }}
                onConfirm={(reason) =>
                  revertTarget?.historyId &&
                  revertMutation.mutate({
                    history_id: revertTarget.historyId,
                    expected_version: task.version,
                    reason,
                  })
                }
              />

              <TransitionDialog
                task={task ?? null}
                transition={transitionDialog}
                pending={transitionMutation.isPending}
                error={transitionError}
                onClose={() => { setTransitionDialog(null); setTransitionError(null); }}
                onSubmit={(attributes) =>
                  transitionDialog && transitionMutation.mutate({ key: transitionDialog.key, attributes })
                }
              />

              <VersionConflictDialog
                open={conflictOpen}
                details={conflict}
                cardLabel={`#${task.number} ${task.title}`}
                pending={reapplyMutation.isPending}
                error={
                  reapplyMutation.error && !versionConflictDetails(reapplyMutation.error)
                    ? "Could not re-apply the edit"
                    : null
                }
                onReload={() => void reloadLatest()}
                onReapply={() => reapplyMutation.mutate()}
                onClose={() => {
                  if (!reapplyMutation.isPending) setConflictOpen(false);
                }}
              />
            </div>
          ) : null}

          {tab === "handoffs" ? (
            <Suspense fallback={<SkeletonList rows={4} />}>
              <HandoffTimeline
                taskId={task.id}
                handoffs={handoffs}
                isLoading={handoffsQuery.isLoading}
                error={handoffsQuery.error}
                onRetry={() => void handoffsQuery.refetch()}
                nameOf={nameOf}
              />
            </Suspense>
          ) : null}

          {tab === "thread" ? (
            <Suspense fallback={<SkeletonList rows={4} />}>
              <TaskThread
                taskId={task.id}
                comments={comments}
                isLoading={commentsQuery.isLoading}
                error={commentsQuery.error}
                onRetry={() => void commentsQuery.refetch()}
                nameOf={nameOf}
                hasMore={!!commentsQuery.hasNextPage}
                isLoadingMore={commentsQuery.isFetchingNextPage}
                onLoadMore={loadMoreComments}
              />
            </Suspense>
          ) : null}

          {tab === "activity" ? (
            <Suspense fallback={<SkeletonList rows={4} />}>
              <TaskActivity
                history={history}
                comments={comments}
                isLoading={historyQuery.isLoading || commentsQuery.isLoading}
                error={historyQuery.error ?? commentsQuery.error}
                onRetry={() => {
                  void historyQuery.refetch();
                  void commentsQuery.refetch();
                }}
                nameOf={nameOf}
                hasMore={!!historyQuery.hasNextPage || !!commentsQuery.hasNextPage}
                isLoadingMore={historyQuery.isFetchingNextPage || commentsQuery.isFetchingNextPage}
                onLoadMore={loadMoreActivity}
                reactions={reactionsQuery.data ?? []}
                onToggleReaction={(target_type, target_id, emoji) =>
                  reactionMutation.mutate({ target_type, target_id, emoji })
                }
                onRevert={(entry) => setRevertTarget(entry)}
              />
            </Suspense>
          ) : null}

          {tab === "timeline" ? (
            <Suspense fallback={<SkeletonList rows={4} />}>
              <TaskTimeline taskId={taskId as string} enabled={tab === "timeline"} nameOf={nameOf} />
            </Suspense>
          ) : null}

          {tab === "details" && taskQuery.isFetching ? (
            <p className="text-[10px] text-slate-500">Refreshing…</p>
          ) : null}
        </div>
      )}
    </Drawer>
  );
}

function Fact({ label, value }: { label: string; value: string }) {
  return (
    <div className="min-w-0">
      <dt className="text-[10px] uppercase tracking-wide text-slate-500">{label}</dt>
      <dd className="mt-0.5 truncate text-slate-200" title={value}>
        {value || "—"}
      </dd>
    </div>
  );
}
