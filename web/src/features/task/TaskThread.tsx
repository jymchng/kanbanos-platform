import { useEffect, useMemo, useRef, useState } from "react";
import { useMutation, useQueryClient } from "@tanstack/react-query";
import { addTaskComment, attachmentContentUrl, TaskComment } from "@/lib/api";
import { Badge } from "@/components/ui/Badge";
import { Button } from "@/components/ui/Button";
import { EmptyState } from "@/components/ui/EmptyState";
import { ErrorState } from "@/components/ui/ErrorState";
import { SkeletonList } from "@/components/ui/Skeleton";
import { Textarea } from "@/components/ui/Textarea";
import { cn } from "@/components/ui/cn";
import { useToast } from "@/components/feedback/Toast";
import { formatDateTime, formatRelative, initialsOf } from "@/lib/format";
import { useScreenshotUploads } from "./AttachmentUploader";
import {
  buildCommentThreads,
  CommentThreadNode,
  countThreadComments,
  readResolvedComments,
  writeResolvedComments,
} from "./taskDetailHelpers";

interface ReplyTarget {
  commentId: string;
  authorId: string;
  authorName: string;
  excerpt: string;
}

export interface TaskThreadProps {
  taskId: string;
  comments: TaskComment[];
  isLoading: boolean;
  error?: unknown;
  onRetry: () => void;
  nameOf: (identityId: string) => string;
}

function errorMessage(error: unknown): string {
  return error instanceof Error ? error.message : "Failed to load comments";
}

export function TaskThread({ taskId, comments, isLoading, error, onRetry, nameOf }: TaskThreadProps) {
  const queryClient = useQueryClient();
  const toast = useToast();
  const [draft, setDraft] = useState("");
  const [internal, setInternal] = useState(false);
  const [replyTo, setReplyTo] = useState<ReplyTarget | null>(null);
  const [resolved, setResolved] = useState<Set<string>>(() => readResolvedComments(taskId));
  const textareaRef = useRef<HTMLTextAreaElement | null>(null);
  const screenshotUploads = useScreenshotUploads(taskId);

  useEffect(() => {
    setResolved(readResolvedComments(taskId));
    setReplyTo(null);
    setDraft("");
  }, [taskId]);

  useEffect(() => {
    if (!replyTo) return;
    textareaRef.current?.focus();
  }, [replyTo]);

  const threads = useMemo(() => buildCommentThreads(comments), [comments]);

  const commentMutation = useMutation({
    mutationFn: (input: { body: string; mentions?: string[] }) =>
      addTaskComment(taskId, input.body, { internal, mentions: input.mentions }),
    onSuccess: () => {
      setDraft("");
      setReplyTo(null);
      setInternal(false);
      toast({ variant: "success", title: "Comment posted" });
      void queryClient.invalidateQueries({ queryKey: ["task-comments", taskId] });
      void queryClient.invalidateQueries({ queryKey: ["task-history", taskId] });
    },
    onError: (mutationError: unknown) => {
      toast({ variant: "error", title: "Comment failed", description: errorMessage(mutationError) });
    },
  });

  const toggleResolved = (commentId: string) => {
    const next = new Set(resolved);
    if (next.has(commentId)) next.delete(commentId);
    else next.add(commentId);
    setResolved(next);
    writeResolvedComments(taskId, next);
  };

  const submit = () => {
    const trimmed = draft.trim();
    if (!trimmed || commentMutation.isPending) return;
    const quote = replyTo
      ? `> ${replyTo.excerpt
          .split("\n")
          .slice(0, 3)
          .join("\n> ")}\n\n`
      : "";
    commentMutation.mutate({
      body: `${quote}${trimmed}`,
      mentions: replyTo ? [replyTo.authorId] : undefined,
    });
  };

  if (isLoading) return <SkeletonList rows={3} />;
  if (error) {
    return (
      <ErrorState
        title="Could not load the thread"
        description={errorMessage(error)}
        onRetry={onRetry}
      />
    );
  }

  return (
    <div className="space-y-4">
      {threads.length === 0 ? (
        <EmptyState
          title="No comments yet"
          description="Start the thread with a question, a decision or a handoff note."
        />
      ) : (
        <div className="space-y-3">
          {threads.map((node) => (
            <CommentNode
              key={node.comment.id}
              node={node}
              depth={0}
              nameOf={nameOf}
              resolved={resolved}
              onToggleResolve={toggleResolved}
              onReply={(target) =>
                setReplyTo({
                  commentId: target.comment.id,
                  authorId: target.comment.author_id,
                  authorName: nameOf(target.comment.author_id),
                  excerpt: target.comment.body,
                })
              }
            />
          ))}
        </div>
      )}

      <div className="rounded-lg border border-slate-800 bg-slate-900/70 p-3">
        {replyTo ? (
          <div className="mb-2 flex items-center gap-2 rounded border border-indigo-900/60 bg-indigo-950/40 px-2 py-1 text-[11px] text-indigo-200">
            <span className="truncate">
              Replying to {replyTo.authorName}
            </span>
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
              ? `Reply to ${replyTo.authorName}... (paste a screenshot to attach it)`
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
            onClick={submit}
          >
            {commentMutation.isPending ? "Posting..." : replyTo ? "Reply" : "Comment"}
          </Button>
        </div>
      </div>
    </div>
  );
}

interface CommentNodeProps {
  node: CommentThreadNode;
  depth: number;
  nameOf: (identityId: string) => string;
  resolved: Set<string>;
  onToggleResolve: (commentId: string) => void;
  onReply: (node: CommentThreadNode) => void;
}

function CommentNode({ node, depth, nameOf, resolved, onToggleResolve, onReply }: CommentNodeProps) {
  const { comment, children } = node;
  const [showResolved, setShowResolved] = useState(false);
  const isResolved = resolved.has(comment.id);
  const authorName = nameOf(comment.author_id);
  const hiddenReplies = countThreadComments(children);

  return (
    <div className={cn(depth > 0 && "ml-3 border-l border-slate-800 pl-3")}>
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
          <span className="text-[10px] uppercase tracking-wide text-slate-500">{comment.author_type}</span>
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
            onClick={() => setShowResolved((value) => !value)}
            className="mt-1 text-xs text-slate-400 underline-offset-2 hover:text-slate-200 hover:underline"
          >
            {showResolved ? "Hide resolved comment" : "Show resolved comment"}
          </button>
        ) : (
          <p className="mt-1.5 whitespace-pre-wrap text-xs text-slate-200">{comment.body}</p>
        )}
        <div className="mt-1.5 flex items-center gap-3">
          <button
            type="button"
            onClick={() => onReply(node)}
            className="text-[11px] text-indigo-300 hover:text-indigo-200"
          >
            Reply
          </button>
          <button
            type="button"
            onClick={() => onToggleResolve(comment.id)}
            title="Resolution is stored in this browser until the API supports it."
            className="text-[11px] text-slate-400 hover:text-slate-200"
          >
            {isResolved ? "Reopen" : "Resolve"}
          </button>
          {isResolved && hiddenReplies > 0 && !showResolved ? (
            <button
              type="button"
              onClick={() => setShowResolved(true)}
              className="text-[11px] text-slate-500 hover:text-slate-300"
            >
              Show {hiddenReplies} {hiddenReplies === 1 ? "reply" : "replies"}
            </button>
          ) : null}
        </div>
      </div>
      {children.length > 0 && (!isResolved || showResolved) ? (
        <div className="mt-2 space-y-2">
          {children.map((child) => (
            <CommentNode
              key={child.comment.id}
              node={child}
              depth={Math.min(depth + 1, 4)}
              nameOf={nameOf}
              resolved={resolved}
              onToggleResolve={onToggleResolve}
              onReply={onReply}
            />
          ))}
        </div>
      ) : null}
    </div>
  );
}
