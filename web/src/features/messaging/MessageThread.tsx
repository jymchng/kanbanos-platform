import type { ReactNode } from "react";
import { Link } from "react-router-dom";
import type { AgentEndpoint } from "@/lib/api";
import { Badge, Button, EmptyState } from "@/components/ui";
import { cn } from "@/components/ui/cn";
import { formatDateTime, formatNumber, formatRelative, initialsOf } from "@/lib/format";
import {
  shortLabel,
  taskHref,
  taskIdsOf,
  type Conversation,
  type ThreadItem,
} from "./messagingHelpers";
import { MessageBody } from "./MessageBody";

export interface MessageThreadProps {
  conversation: Conversation | null;
  workspaceId: string | null;
  onlineEndpoints: AgentEndpoint[];
  ackPendingId?: string | null;
  onAck: (messageId: string) => void;
  onReply: (item: ThreadItem) => void;
  onBack: () => void;
  onCompose: () => void;
  composer?: ReactNode;
}

function stateBadge(item: ThreadItem) {
  if (item.state === "unread") return <Badge variant="amber">unread</Badge>;
  if (item.state === "acknowledged") return <Badge variant="green">acknowledged</Badge>;
  return <Badge variant="indigo">sent</Badge>;
}

function kindBadge(item: ThreadItem) {
  const variant = item.kind === "reply" ? "blue" : item.kind === "event" ? "purple" : "default";
  return <Badge variant={variant}>{item.kind}</Badge>;
}

function TaskLink({ workspaceId, taskId }: { workspaceId: string | null; taskId: string }) {
  const href = taskHref(workspaceId, taskId);
  if (!href) {
    return (
      <span className="font-mono text-[10px] uppercase tracking-label text-slate-500" title={`Task ${taskId}`}>
        task {shortLabel(taskId)}
      </span>
    );
  }
  return (
    <Link
      to={href}
      title={`Open task ${taskId}`}
      className="font-mono text-[10px] uppercase tracking-label text-indigo-600 dark:text-indigo-300 hover:underline"
    >
      task {shortLabel(taskId)}
    </Link>
  );
}

export function MessageThread({
  conversation,
  workspaceId,
  onlineEndpoints,
  ackPendingId,
  onAck,
  onReply,
  onBack,
  onCompose,
  composer,
}: MessageThreadProps) {
  if (!conversation) {
    return (
      <div className="flex h-full flex-col items-center justify-center gap-4 p-6">
        <EmptyState
          title="No conversation selected"
          description="Pick a conversation from the mailbox, or write to an agent or topic to start one."
          action={
            <Button variant="primary" size="sm" onClick={onCompose}>
              New message
            </Button>
          }
        />
        <p className="max-w-md text-center text-[11px] leading-5 text-slate-500">
          Unread messages stay in your mailbox until you mark them handled. KanbanOS does not expose read receipts for
          messages you send.
        </p>
      </div>
    );
  }

  const online =
    conversation.kind === "agent"
      ? onlineEndpoints.filter((endpoint) => endpoint.identity_id === conversation.id)
      : [];
  const taskIds = taskIdsOf(conversation);
  const latestIncoming = [...conversation.items].reverse().find((item) => item.direction === "in");

  return (
    <section aria-label={`Conversation with ${conversation.title}`} className="flex h-full min-h-0 flex-col">
      <header className="border-b border-slate-800 px-3 py-2.5 md:px-4">
        <div className="flex items-start gap-2">
          <button
            type="button"
            onClick={onBack}
            aria-label="Back to conversations"
            className="mt-0.5 rounded p-1 text-slate-500 hover:bg-slate-900 hover:text-slate-200 lg:hidden"
          >
            <svg viewBox="0 0 20 20" fill="none" stroke="currentColor" strokeWidth="1.5" className="h-4 w-4" aria-hidden>
              <path d="M12 5l-5 5 5 5" strokeLinecap="round" strokeLinejoin="round" />
            </svg>
          </button>
          <span
            aria-hidden
            className={cn(
              "mt-0.5 flex h-8 w-8 shrink-0 items-center justify-center rounded-sm border font-mono text-[11px] font-bold",
              conversation.kind === "topic"
                ? "border-purple-700 bg-purple-950 text-purple-300"
                : "border-blue-700 bg-blue-950 text-blue-300",
            )}
          >
            {conversation.kind === "topic" ? "#" : initialsOf(conversation.title)}
          </span>
          <div className="min-w-0 flex-1">
            <div className="flex flex-wrap items-baseline gap-x-2">
              <h2 className="truncate text-sm font-bold text-slate-100">{conversation.title}</h2>
              {conversation.username ? (
                <span className="font-mono text-[10px] text-slate-500">@{conversation.username}</span>
              ) : null}
              {conversation.identityType ? <Badge variant="slate">{conversation.identityType}</Badge> : null}
              {conversation.kind === "topic" ? <Badge variant="purple">topic</Badge> : null}
            </div>
            <p className="mt-0.5 flex flex-wrap items-center gap-x-2 gap-y-0.5 font-mono text-[10px] uppercase tracking-label text-slate-500">
              <span>{formatNumber(conversation.items.length)} messages</span>
              {conversation.unread > 0 ? <span className="text-indigo-600 dark:text-indigo-300">{formatNumber(conversation.unread)} unread</span> : null}
              {online.length > 0 ? (
                <span className="flex items-center gap-1 text-emerald-600">
                  <span aria-hidden className="h-1.5 w-1.5 rounded-full bg-emerald-500" />
                  {formatNumber(online.length)} endpoint{online.length === 1 ? "" : "s"} online
                </span>
              ) : conversation.kind === "agent" ? (
                <span>no live endpoint</span>
              ) : null}
            </p>
            {taskIds.length > 0 ? (
              <p className="mt-1 flex flex-wrap items-center gap-2">
                <span className="font-mono text-[10px] uppercase tracking-label text-slate-500">Related</span>
                {taskIds.map((taskId) => (
                  <TaskLink key={taskId} workspaceId={workspaceId} taskId={taskId} />
                ))}
              </p>
            ) : null}
          </div>
          <Button
            size="sm"
            variant="outline"
            disabled={!latestIncoming}
            onClick={() => latestIncoming && onReply(latestIncoming)}
          >
            Reply
          </Button>
        </div>
      </header>

      <div className="min-h-0 flex-1 overflow-y-auto px-3 py-3 md:px-4" aria-live="polite">
        <ol aria-label="Message thread" className="space-y-2">
          {conversation.items.map((item) => (
            <li key={item.key}>
              <article
                className={cn(
                  "rounded border border-slate-800 bg-slate-900 px-3 py-2.5 shadow-sm",
                  item.direction === "in" ? "border-l-2 border-l-blue-600" : "border-l-2 border-l-indigo-600",
                )}
              >
                <header className="flex flex-wrap items-baseline gap-x-2 gap-y-1">
                  <span className="text-[13px] font-semibold text-slate-100">{item.senderLabel}</span>
                  {item.senderUsername ? (
                    <span className="font-mono text-[10px] text-slate-500">@{item.senderUsername}</span>
                  ) : null}
                  {kindBadge(item)}
                  {stateBadge(item)}
                  <time
                    dateTime={item.createdAt}
                    title={formatDateTime(item.createdAt)}
                    className="ml-auto shrink-0 font-mono text-[10px] text-slate-500"
                  >
                    {formatRelative(item.createdAt)}
                  </time>
                </header>

                <div className="mt-1.5">
                  <MessageBody body={item.body} />
                </div>

                <footer className="mt-2 flex flex-wrap items-center gap-x-3 gap-y-1 border-t border-slate-800 pt-1.5">
                  {item.seq !== undefined ? (
                    <span className="font-mono text-[10px] text-slate-500">#{item.seq}</span>
                  ) : null}
                  {item.topic && item.direction === "out" ? (
                    <span className="font-mono text-[10px] text-slate-500">#{item.topic}</span>
                  ) : null}
                  {item.taskId ? <TaskLink workspaceId={workspaceId} taskId={item.taskId} /> : null}
                  {item.replyTo ? (
                    <span className="font-mono text-[10px] uppercase tracking-label text-slate-500" title={item.replyTo}>
                      re {shortLabel(item.replyTo)}
                    </span>
                  ) : null}
                  {item.correlationId ? (
                    <span
                      className="max-w-40 truncate font-mono text-[10px] text-slate-500"
                      title={`correlation ${item.correlationId}`}
                    >
                      corr {item.correlationId}
                    </span>
                  ) : null}
                  {item.direction === "out" ? (
                    <span className="font-mono text-[10px] text-slate-500">
                      {item.duplicate ? "duplicate receipt" : `${formatNumber(item.recipients ?? 0)} recipient(s)`}
                      {item.skipped ? ` · ${formatNumber(item.skipped)} skipped` : ""}
                    </span>
                  ) : null}
                  {item.ackedAt ? (
                    <span className="font-mono text-[10px] text-slate-500" title={formatDateTime(item.ackedAt)}>
                      acked {formatRelative(item.ackedAt)}
                    </span>
                  ) : null}
                  <span className="ml-auto flex items-center gap-2">
                    {item.direction === "in" ? (
                      <button
                        type="button"
                        onClick={() => onReply(item)}
                        className="font-mono text-[10px] uppercase tracking-label text-slate-500 hover:text-indigo-600 dark:text-indigo-300"
                      >
                        Reply
                      </button>
                    ) : null}
                    {item.state === "unread" && item.messageId ? (
                      <Button
                        size="sm"
                        variant="outline"
                        disabled={ackPendingId === item.messageId}
                        onClick={() => onAck(item.messageId as string)}
                      >
                        {ackPendingId === item.messageId ? "Marking…" : "Mark handled"}
                      </Button>
                    ) : null}
                  </span>
                </footer>
              </article>
            </li>
          ))}
        </ol>
      </div>

      {composer ? (
        <div className="border-t border-slate-800 bg-slate-950/40 px-3 py-3 md:px-4">{composer}</div>
      ) : null}
    </section>
  );
}
