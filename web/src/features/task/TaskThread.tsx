import { memo, useCallback, useEffect, useMemo, useRef, useState } from "react";
import { useMutation, useQueryClient } from "@tanstack/react-query";
import {
  addTaskComment,
  attachmentContentUrl,
  getSessionIdentity,
  resolveTaskComment,
  TaskComment,
  unresolveTaskComment,
} from "@/lib/api";
import { errText } from "@/lib/errors";
import { useOfflineMutation } from "@/lib/offline";
import { Badge } from "@/components/ui/Badge";
import { Button } from "@/components/ui/Button";
import { EmptyState } from "@/components/ui/EmptyState";
import { ErrorState } from "@/components/ui/ErrorState";
import { SkeletonList } from "@/components/ui/Skeleton";
import { Textarea } from "@/components/ui/Textarea";
import { VirtualList } from "@/components/ui/VirtualList";
import { cn } from "@/components/ui/cn";
import { useToast } from "@/components/feedback/Toast";
import { formatDateTime, formatNumber, formatRelative, initialsOf } from "@/lib/format";
import { useLocale } from "@/lib/locale";
import { recordCommentRender } from "@/lib/renderStats";
import { useScreenshotUploads } from "./AttachmentUploader";
import {
  commentAuthor,
  appendCommentToPages,
  buildCommentThreads,
  CommentPages,
  flattenThreadRows,
  ThreadRow,
  updateCommentPages,
} from "./taskDetailHelpers";

export interface TaskThreadProps {
  taskId: string;
  comments: TaskComment[];
  isLoading: boolean;
  error?: unknown;
  onRetry: () => void;
  nameOf: (identityId: string) => string;
  hasMore: boolean;
  isLoadingMore: boolean;
  onLoadMore: () => void;
}

let optimisticSeq = 0;

export function TaskThread({
  taskId,
  comments,
  isLoading,
  error,
  onRetry,
  nameOf,
  hasMore,
  isLoadingMore,
  onLoadMore,
}: TaskThreadProps) {
  const queryClient = useQueryClient();
  const toast = useToast();
  const [draft, setDraft] = useState("");
  const [internal, setInternal] = useState(false);
  const [replyTo, setReplyTo] = useState<TaskComment | null>(null);
  const [expanded, setExpanded] = useState<Set<string>>(() => new Set());
  const textareaRef = useRef<HTMLTextAreaElement | null>(null);
  const screenshotUploads = useScreenshotUploads(taskId);
  const commentsKey = ["task-comments", taskId];

  useEffect(() => {
    setReplyTo(null);
    setDraft("");
    setExpanded(new Set());
  }, [taskId]);

  useEffect(() => {
    if (!replyTo) return;
    textareaRef.current?.focus();
  }, [replyTo]);

  const threads = useMemo(() => buildCommentThreads(comments), [comments]);
  const rows = useMemo(() => flattenThreadRows(threads, expanded), [threads, expanded]);

  // Replies are optimistic: the new comment appears immediately and the
  // snapshot is restored if the API rejects it.
  const commentMutation = useOfflineMutation({
    mutationFn: (input: { body: string; parentId: string | null; mentions?: string[]; internal: boolean }) =>
      addTaskComment(taskId, input.body, {
        internal: input.internal,
        mentions: input.mentions,
        parentCommentId: input.parentId,
      }),
    onMutate: async (input) => {
      await queryClient.cancelQueries({ queryKey: commentsKey });
      const previous = queryClient.getQueryData<CommentPages>(commentsKey);
      const identity = getSessionIdentity();
      const now = new Date().toISOString();
      optimisticSeq += 1;
      const optimistic: TaskComment = {
        id: `optimistic-${optimisticSeq}`,
        tenant_id: identity?.tenant_id ?? "",
        task_id: taskId,
        parent_id: input.parentId,
        author_id: identity?.id ?? "you",
        author_type: "human",
        body: input.body,
        internal: input.internal,
        mentions: input.mentions ?? [],
        created_at: now,
        updated_at: now,
      };
      queryClient.setQueryData<CommentPages | undefined>(commentsKey, (old) =>
        appendCommentToPages(old, optimistic),
      );
      return { previous, optimisticId: optimistic.id };
    },
    onError: (mutationError: unknown, _input, context) => {
      if (context?.previous !== undefined) {
        queryClient.setQueryData(commentsKey, context.previous);
      } else {
        queryClient.setQueryData<CommentPages | undefined>(commentsKey, (old) =>
          updateCommentPages(old, (comment) => (comment.id === context?.optimisticId ? null : comment)),
        );
      }
      toast({ variant: "error", title: "Comment failed", description: errText(mutationError, "Failed to load comments") });
    },
    onSuccess: (saved, _input, context) => {
      queryClient.setQueryData<CommentPages | undefined>(commentsKey, (old) =>
        updateCommentPages(old, (comment) => (comment.id === context?.optimisticId ? saved : comment)),
      );
    },
  });

  // Resolution is optimistic too: toggling flips the badge instantly and the
  // previous thread shape is restored when the server rejects the change.
  const resolveMutation = useMutation({
    mutationFn: (input: { commentId: string; resolved: boolean }) =>
      input.resolved
        ? resolveTaskComment(taskId, input.commentId)
        : unresolveTaskComment(taskId, input.commentId),
    onMutate: async (input) => {
      await queryClient.cancelQueries({ queryKey: commentsKey });
      const previous = queryClient.getQueryData<CommentPages>(commentsKey);
      queryClient.setQueryData<CommentPages | undefined>(commentsKey, (old) =>
        updateCommentPages(old, (comment) =>
          comment.id === input.commentId
            ? {
                ...comment,
                resolved_at: input.resolved ? new Date().toISOString() : null,
                resolved_by: input.resolved ? "pending" : "",
              }
            : comment,
        ),
      );
      return { previous };
    },
    onError: (mutationError: unknown, _input, context) => {
      if (context?.previous !== undefined) queryClient.setQueryData(commentsKey, context.previous);
      toast({
        variant: "error",
        title: "Could not update resolution",
        description: errText(mutationError, "Failed to load comments"),
      });
    },
    onSuccess: (saved) => {
      queryClient.setQueryData<CommentPages | undefined>(commentsKey, (old) =>
        updateCommentPages(old, (comment) => (comment.id === saved.id ? saved : comment)),
      );
    },
  });

  const resolveMutate = resolveMutation.mutate;
  const toggleResolve = useCallback(
    (comment: TaskComment) => resolveMutate({ commentId: comment.id, resolved: !comment.resolved_at }),
    [resolveMutate],
  );
  const toggleExpand = useCallback((commentId: string) => {
    setExpanded((current) => {
      const next = new Set(current);
      if (next.has(commentId)) next.delete(commentId);
      else next.add(commentId);
      return next;
    });
  }, []);
  const startReply = useCallback((comment: TaskComment) => setReplyTo(comment), []);

  const submit = () => {
    const trimmed = draft.trim();
    if (!trimmed || commentMutation.isPending) return;
    const quote = replyTo
      ? `> ${replyTo.body
          .split("\n")
          .slice(0, 3)
          .join("\n> ")}\n\n`
      : "";
    const input = {
      body: `${quote}${trimmed}`,
      parentId: replyTo?.id ?? null,
      mentions: replyTo ? [replyTo.author_id] : undefined,
      internal,
    };
    commentMutation.mutate(input, {
      onSuccess: () => {
        setDraft("");
        setReplyTo(null);
        setInternal(false);
        toast({ variant: "success", title: "Comment posted" });
      },
    });
  };

  const getRowKey = useCallback((row: ThreadRow) => row.comment.id, []);
  const renderRow = useCallback(
    (row: ThreadRow) => (
      <CommentRow
        row={row}
        nameOf={nameOf}
        expanded={expanded.has(row.comment.id)}
        onToggleExpand={toggleExpand}
        onToggleResolve={toggleResolve}
        onReply={startReply}
      />
    ),
    [nameOf, expanded, toggleExpand, toggleResolve, startReply],
  );

  if (isLoading) return <SkeletonList rows={3} />;
  if (error) {
    return (
      <ErrorState title="Could not load the thread" description={errText(error, "Failed to load comments")} onRetry={onRetry} />
    );
  }

  return (
    <div className="space-y-3">
      {rows.length === 0 ? (
        <EmptyState
          title="No comments yet"
          description="Start the thread with a question, a decision or a handoff note."
        />
      ) : (
        <VirtualList
          items={rows}
          getKey={getRowKey}
          renderItem={renderRow}
          estimateSize={96}
          className="max-h-[55vh] min-h-24 pr-1"
          hasMore={hasMore}
          onEndReached={onLoadMore}
          footer={
            isLoadingMore ? (
              <p className="py-2 text-center text-xs text-slate-500">Loading more comments…</p>
            ) : hasMore ? (
              <p className="py-2 text-center text-xs text-slate-600">Scroll for more comments</p>
            ) : null
          }
        />
      )}

      <div className="rounded-lg border border-slate-800 bg-slate-900/70 p-3">
        {replyTo ? (
          <div className="mb-2 flex items-center gap-2 rounded border border-indigo-900/60 bg-indigo-950/40 px-2 py-1 text-[11px] text-indigo-200">
            <span className="truncate">Replying to {commentAuthor(replyTo, nameOf)}</span>
            <button
              type="button"
              onClick={() => setReplyTo(null)}
              className="ml-auto text-indigo-300 hover:text-indigo-100"
              aria-label="Cancel reply"
            >
              ×
            </button>
          </div>
        ) : null}
        <Textarea
          ref={textareaRef}
          rows={3}
          value={draft}
          maxLength={10000}
          onChange={(event) => setDraft(event.target.value)}
          onKeyDown={(event) => {
            if (event.key === "Escape" && replyTo) {
              event.preventDefault();
              setReplyTo(null);
              return;
            }
            if ((event.metaKey || event.ctrlKey) && event.key === "Enter") submit();
          }}
          onPaste={(event) =>
            screenshotUploads.handlePaste(event, (attachment) => {
              const markdown = `![${attachment.file_name}](${attachmentContentUrl(attachment.id)})`;
              setDraft((current) => `${current}${current && !current.endsWith("\n") ? "\n" : ""}${markdown}\n`);
            })
          }
          onDragOver={(event) => event.preventDefault()}
          onDrop={(event) => {
            event.preventDefault();
            const files = Array.from(event.dataTransfer.files);
            if (files.length > 0) screenshotUploads.uploadFiles(files);
          }}
          placeholder={
            replyTo
              ? `Reply to ${commentAuthor(replyTo, nameOf)}... (paste a screenshot to attach it)`
              : "Write a comment... (paste a screenshot to attach it)"
          }
        />
        <div className="mt-2 flex flex-wrap items-center gap-3">
          <label className="flex items-center gap-1.5 text-xs text-slate-400">
            <input
              type="checkbox"
              checked={internal}
              onChange={(event) => setInternal(event.target.checked)}
              className="rounded border-slate-600 bg-slate-900"
            />
            Internal note
          </label>
          <span className="text-[10px] text-slate-500">Ctrl/Cmd+Enter to post</span>
          <Button
            size="sm"
            className="ml-auto min-w-24"
            disabled={!draft.trim() || commentMutation.isPending}
            onClick={(event) => {
              // The button is disabled while posting, which would drop the
              // focus of the keyboard. A mouse or finger (detail > 0) keeps
              // its place, so that no on-screen keyboard opens.
              if (event.detail === 0) textareaRef.current?.focus();
              submit();
            }}
          >
            {commentMutation.isPending ? "Posting..." : replyTo ? "Reply" : "Comment"}
          </Button>
        </div>
      </div>
    </div>
  );
}

interface CommentRowProps {
  row: ThreadRow;
  nameOf: (identityId: string) => string;
  expanded: boolean;
  onToggleExpand: (commentId: string) => void;
  onToggleResolve: (comment: TaskComment) => void;
  onReply: (comment: TaskComment) => void;
}

function CommentRowInner({
  row,
  nameOf,
  expanded,
  onToggleExpand,
  onToggleResolve,
  onReply,
}: CommentRowProps) {
  useLocale();
  const { comment, depth, hiddenReplies } = row;
  if (import.meta.env.DEV) recordCommentRender(comment.id);
  const isResolved = !!comment.resolved_at;
  const authorName = commentAuthor(comment, nameOf);

  return (
    <div className={cn("pb-2", depth > 0 && "ml-3 border-l border-slate-800 pl-3")} data-comment-id={comment.id}>
      <div
        className={cn(
          "rounded-md border px-3 py-2",
          isResolved ? "border-emerald-900/50 bg-emerald-950/20" : "border-slate-800 bg-slate-900/70",
        )}
      >
        <div className="flex flex-wrap items-center gap-2">
          <span className="flex h-5 w-5 items-center justify-center rounded-full bg-indigo-600/30 text-[9px] font-semibold text-indigo-200">
            {initialsOf(authorName)}
          </span>
          <span className="text-xs font-medium text-slate-200">{authorName}</span>
          <span className="text-[10px] uppercase tracking-wide text-slate-500">{comment.automation ? "automation" : comment.author_type}</span>
          <span className="text-[10px] text-slate-500" title={formatDateTime(comment.created_at)}>
            {formatRelative(comment.created_at)}
          </span>
          {comment.internal ? <Badge variant="amber">internal</Badge> : null}
          {comment.parent_id ? <Badge variant="slate">reply</Badge> : null}
          {isResolved ? <Badge variant="green">resolved</Badge> : null}
        </div>
        {isResolved ? (
          <button
            type="button"
            onClick={() => onToggleExpand(comment.id)}
            className="mt-1 text-xs text-slate-400 underline-offset-2 hover:text-slate-200 hover:underline"
          >
            {expanded ? "Hide resolved comment" : "Show resolved comment"}
          </button>
        ) : (
          <p className="mt-1.5 whitespace-pre-wrap break-words text-xs text-slate-200 [overflow-wrap:anywhere]">{comment.body}</p>
        )}
        {expanded && isResolved ? (
          <p className="mt-1.5 whitespace-pre-wrap break-words text-xs text-slate-200 [overflow-wrap:anywhere]">{comment.body}</p>
        ) : null}
        <div className="mt-1.5 flex items-center gap-3">
          <button
            type="button"
            onClick={() => onReply(comment)}
            className="text-[11px] text-indigo-300 hover:text-indigo-200"
          >
            Reply
          </button>
          <button
            type="button"
            onClick={() => onToggleResolve(comment)}
            className="text-[11px] text-slate-400 hover:text-slate-200"
          >
            {isResolved ? "Reopen" : "Resolve"}
          </button>
          {isResolved && hiddenReplies > 0 && !expanded ? (
            <button
              type="button"
              onClick={() => onToggleExpand(comment.id)}
              className="text-[11px] text-slate-500 hover:text-slate-300"
            >
              Show {formatNumber(hiddenReplies)} {hiddenReplies === 1 ? "reply" : "replies"}
            </button>
          ) : null}
        </div>
      </div>
    </div>
  );
}

/**
 * A single reply re-renders only its own row: the comparator keys on the
 * comment object identity, so untouched comments keep their memoized render.
 */
export const CommentRow = memo(CommentRowInner, (prev, next) => {
  return (
    prev.row.comment === next.row.comment &&
    prev.row.depth === next.row.depth &&
    prev.row.hiddenReplies === next.row.hiddenReplies &&
    prev.expanded === next.expanded &&
    prev.nameOf === next.nameOf &&
    prev.onToggleExpand === next.onToggleExpand &&
    prev.onToggleResolve === next.onToggleResolve &&
    prev.onReply === next.onReply
  );
});
