import { Badge, Button, EmptyState, ErrorState, SkeletonList } from "@/components/ui";
import { cn } from "@/components/ui/cn";
import { formatDateTime, formatNumber, formatRelative, initialsOf } from "@/lib/format";
import { previewOf, shortLabel, type Conversation } from "./messagingHelpers";

export interface ConversationListProps {
  conversations: Conversation[];
  selectedKey: string | null;
  onSelect: (key: string) => void;
  loading: boolean;
  error: unknown;
  onRetry: () => void;
  onCompose: () => void;
}

function errorText(error: unknown): string {
  if (error instanceof Error) return error.message;
  return error ? String(error) : "";
}

export function ConversationList({
  conversations,
  selectedKey,
  onSelect,
  loading,
  error,
  onRetry,
  onCompose,
}: ConversationListProps) {
  if (loading) {
    return (
      <div className="p-3" aria-busy="true" aria-label="Loading conversations">
        <SkeletonList rows={5} />
      </div>
    );
  }
  if (error) {
    return (
      <div className="p-3">
        <ErrorState
          title="Could not read your mailbox"
          description={errorText(error)}
          onRetry={onRetry}
          retryLabel="Retry"
        />
      </div>
    );
  }
  if (conversations.length === 0) {
    return (
      <div className="p-3">
        <EmptyState
          title="No messages yet"
          description="Messages that agents, people or topics send to you arrive here. Write first to start a conversation."
          action={
            <Button variant="primary" size="sm" onClick={onCompose}>
              New message
            </Button>
          }
        />
      </div>
    );
  }

  return (
    <ul role="list" aria-label="Conversations" className="divide-y divide-slate-800">
      {conversations.map((conversation) => {
        const selected = conversation.key === selectedKey;
        const latest = conversation.latest;
        return (
          <li key={conversation.key}>
            <button
              type="button"
              onClick={() => onSelect(conversation.key)}
              aria-current={selected ? "true" : undefined}
              className={cn(
                "flex w-full items-start gap-2.5 px-3 py-2.5 text-left transition-colors",
                "hover:bg-slate-950/70 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-inset focus-visible:ring-indigo-600",
                selected && "bg-indigo-950/40",
              )}
            >
              <span
                aria-hidden
                className={cn(
                  "mt-0.5 flex h-7 w-7 shrink-0 items-center justify-center rounded-sm border font-mono text-[10px] font-bold",
                  conversation.kind === "topic"
                    ? "border-purple-700 bg-purple-950 text-purple-300"
                    : "border-blue-700 bg-blue-950 text-blue-300",
                )}
              >
                {conversation.kind === "topic" ? "#" : initialsOf(conversation.title)}
              </span>
              <span className="min-w-0 flex-1">
                <span className="flex items-baseline gap-2">
                  <span className="min-w-0 flex-1 truncate text-[13px] font-semibold text-slate-100">
                    {conversation.title}
                  </span>
                  <time
                    dateTime={latest.createdAt}
                    title={formatDateTime(latest.createdAt)}
                    className="shrink-0 font-mono text-[10px] text-slate-500"
                  >
                    {formatRelative(latest.createdAt)}
                  </time>
                </span>
                <span className="mt-0.5 block truncate text-xs text-slate-400">
                  {latest.direction === "out" ? "You: " : ""}
                  {previewOf(latest.body)}
                </span>
                <span className="mt-1 flex flex-wrap items-center gap-1.5">
                  {conversation.unread > 0 ? (
                    <Badge variant="indigo">{formatNumber(conversation.unread)} unread</Badge>
                  ) : (
                    <span className="font-mono text-[10px] uppercase tracking-label text-slate-500">handled</span>
                  )}
                  {conversation.kind === "topic" ? <Badge variant="purple">topic</Badge> : null}
                  {latest.taskId ? <Badge variant="slate">task {shortLabel(latest.taskId)}</Badge> : null}
                  {latest.kind === "reply" ? <Badge variant="blue">reply</Badge> : null}
                </span>
              </span>
            </button>
          </li>
        );
      })}
    </ul>
  );
}
