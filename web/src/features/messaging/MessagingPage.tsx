/**
 * MessagingPage — the agent messaging console.
 *
 * Wires the existing agent messaging endpoints (docs/api/agent-messaging.md):
 * GET /agent/messages (mailbox), POST /agent/messages (send),
 * POST /agent/messages/{id}/ack, GET /agent/endpoints, GET/PUT/DELETE
 * /agent/topics and DELETE /agent/endpoints/{id}.
 *
 * The mailbox only returns unacknowledged messages and the API has no sent
 * history, so acknowledged messages and outgoing receipts are kept in this
 * view for the session. That is what makes a conversation survive an
 * acknowledgement; a reload starts from the server's mailbox again.
 */
import { useMemo, useState } from "react";
import { useParams } from "react-router-dom";
import { Badge, Button, Tabs } from "@/components/ui";
import { cn } from "@/components/ui/cn";
import { useToast } from "@/components/feedback/Toast";
import {
  getSessionIdentity,
  type AgentEndpoint,
  type AgentMessage,
} from "@/lib/api";
import { lastWorkspaceId } from "@/lib/workspace";
import { AgentDirectory } from "./AgentDirectory";
import { ComposeMessage } from "./ComposeMessage";
import { ConversationList } from "./ConversationList";
import { MessageThread } from "./MessageThread";
import { TopicManager } from "./TopicManager";
import {
  buildComposeTargets,
  buildConversations,
  targetKeyOf,
  targetOfConversation,
  type AcknowledgedMessage,
  type ComposeValue,
  type SentRecord,
  type ThreadItem,
} from "./messagingHelpers";
import {
  useAckAgentMessage,
  useAgentEndpoints,
  useAgentTopics,
  useMailbox,
  useSendAgentMessage,
  useSubscribeAgentTopic,
  useUnsubscribeAgentTopic,
  useWithdrawAgentEndpoint,
} from "./useMessaging";
import { Dialog } from "@/components/ui/Dialog";
import { formatNumber } from "@/lib/format";

type Panel = "inbox" | "agents" | "topics";

const PANEL_TABS = [
  { key: "inbox", label: "Inbox" },
  { key: "agents", label: "Agents" },
  { key: "topics", label: "Topics" },
];

function errorText(error: unknown): string {
  if (error instanceof Error) return error.message;
  if (error && typeof error === "object" && "message" in error) return String((error as { message: unknown }).message);
  return String(error);
}

export default function MessagingPage() {
  const params = useParams();
  const workspaceId = params.workspaceId ?? lastWorkspaceId() ?? null;
  const identity = getSessionIdentity();
  const pushToast = useToast();

  const mailbox = useMailbox();
  const endpointsQuery = useAgentEndpoints();
  const topicsQuery = useAgentTopics();
  const sendMessage = useSendAgentMessage();
  const ackMessage = useAckAgentMessage();
  const subscribeTopic = useSubscribeAgentTopic();
  const unsubscribeTopic = useUnsubscribeAgentTopic();
  const withdrawEndpoint = useWithdrawAgentEndpoint();

  const [panel, setPanel] = useState<Panel>("inbox");
  const [selectedKey, setSelectedKey] = useState<string | null>(null);
  const [acknowledged, setAcknowledged] = useState<AcknowledgedMessage[]>([]);
  const [sent, setSent] = useState<SentRecord[]>([]);
  const [composeOpen, setComposeOpen] = useState(false);
  const [composeTargetKey, setComposeTargetKey] = useState<string | undefined>();
  const [composeNonce, setComposeNonce] = useState(0);
  const [replyTo, setReplyTo] = useState<ThreadItem | null>(null);

  const inbox = mailbox.data?.messages ?? [];
  const endpoints = endpointsQuery.data?.items ?? [];
  const topics = topicsQuery.data ?? [];

  const conversations = useMemo(
    () => buildConversations({ inbox, acknowledged, sent }),
    [inbox, acknowledged, sent],
  );
  const targets = useMemo(
    () => buildComposeTargets({ endpoints, topics, conversations }),
    [endpoints, topics, conversations],
  );

  const selected = conversations.find((conversation) => conversation.key === selectedKey) ?? null;
  const threadTargetKey = selected ? targetKeyOf(targetOfConversation(selected)) : null;
  const threadTargets = threadTargetKey ? targets.filter((target) => target.key === threadTargetKey) : [];
  const unread = conversations.reduce((total, conversation) => total + conversation.unread, 0);
  const refreshing = mailbox.isFetching || endpointsQuery.isFetching || topicsQuery.isFetching;

  function openCompose(targetKey?: string) {
    setComposeTargetKey(targetKey);
    setComposeNonce((nonce) => nonce + 1);
    setComposeOpen(true);
  }

  async function handleSend(value: ComposeValue): Promise<boolean> {
    const receipt = await sendMessage.mutateAsync({
      to: value.target.target,
      kind: value.kind,
      body: value.body,
      reply_to: value.replyTo,
      task_id: value.taskId,
      correlation_id: value.correlationId,
      idempotency_key: value.idempotencyKey,
    });
    const record: SentRecord = {
      receipt,
      target: value.target.target,
      peerKey: value.target.peerKey,
      peerId: value.target.peerId,
      peerTitle: value.target.title,
      peerUsername: value.target.username,
      peerIdentityType: value.target.identityType,
      kind: value.kind,
      body: value.body,
      replyTo: value.replyTo,
      taskId: value.taskId,
      correlationId: value.correlationId,
      sentAt: new Date().toISOString(),
    };
    setSent((current) => [...current, record]);
    setSelectedKey(value.target.peerKey);
    setReplyTo(null);
    pushToast({
      title: receipt.duplicate ? "Already sent" : "Message sent",
      description:
        receipt.duplicate
          ? "The idempotency key matched an earlier message; nothing new was sent."
          : `${formatNumber(receipt.recipients)} recipient(s)${receipt.skipped ? `, ${formatNumber(receipt.skipped)} skipped (mailbox full)` : ""}.`,
      variant: "success",
    });
    return true;
  }

  function handleAck(messageId: string) {
    const message: AgentMessage | undefined = inbox.find((entry) => entry.id === messageId);
    ackMessage.mutate(messageId, {
      onSuccess: (ack) => {
        if (message) {
          setAcknowledged((current) => [...current, { message, ackedAt: ack.acked_at }]);
        }
      },
      onError: (error) => {
        pushToast({ title: "Could not mark the message handled", description: errorText(error), variant: "error" });
      },
    });
  }

  function handleRefresh() {
    void mailbox.refetch();
    void endpointsQuery.refetch();
    void topicsQuery.refetch();
  }

  function handleSubscribe(topic: string) {
    subscribeTopic.mutate(topic, {
      onSuccess: () => pushToast({ title: `Joined #${topic}`, variant: "success" }),
      onError: (error) =>
        pushToast({ title: "Could not join the topic", description: errorText(error), variant: "error" }),
    });
  }

  function handleUnsubscribe(topic: string) {
    unsubscribeTopic.mutate(topic, {
      onSuccess: () => pushToast({ title: `Left #${topic}`, variant: "success" }),
      onError: (error) =>
        pushToast({ title: "Could not leave the topic", description: errorText(error), variant: "error" }),
    });
  }

  function handleWithdraw(endpoint: AgentEndpoint) {
    withdrawEndpoint.mutate(endpoint.id, {
      onSuccess: () => pushToast({ title: "Endpoint withdrawn", variant: "success" }),
      onError: (error) =>
        pushToast({ title: "Could not withdraw the endpoint", description: errorText(error), variant: "error" }),
    });
  }

  return (
    <div className="flex h-full min-h-0 flex-col">
      <header className="border-b border-slate-800 bg-slate-900 px-3 py-2.5 md:px-4">
        <div className="flex flex-wrap items-center gap-x-3 gap-y-2">
          <div className="min-w-0">
            <div className="flex flex-wrap items-center gap-2">
              <h1 className="text-lg font-bold leading-6 tracking-tight text-slate-100">Messages</h1>
              <Badge variant={unread > 0 ? "indigo" : "slate"}>{formatNumber(unread)} unread</Badge>
            </div>
            <p className="mt-0.5 font-mono text-[10px] uppercase tracking-label text-slate-500">
              Agent relay · {identity?.display_name ?? "this identity"}
            </p>
          </div>
          <div className="ml-auto flex items-center gap-2">
            <Button variant="outline" size="sm" onClick={handleRefresh} disabled={refreshing}>
              {refreshing ? "Refreshing…" : "Refresh"}
            </Button>
            <Button variant="primary" size="sm" onClick={() => openCompose()}>
              New message
            </Button>
          </div>
        </div>
      </header>

      <div className="grid min-h-0 flex-1 grid-cols-1 lg:grid-cols-[320px_minmax(0,1fr)]">
        <aside
          aria-label="Mailbox and directory"
          className={cn(
            "min-h-0 flex-col border-slate-800 bg-slate-900 lg:flex lg:border-r",
            selected ? "hidden" : "flex",
          )}
        >
          <Tabs
            items={PANEL_TABS}
            value={panel}
            onChange={(key) => setPanel(key as Panel)}
            className="shrink-0 px-2 pt-1"
          />
          <div className="min-h-0 flex-1 overflow-y-auto">
            {panel === "inbox" ? (
              <ConversationList
                conversations={conversations}
                selectedKey={selectedKey}
                onSelect={(key) => {
                  setSelectedKey(key);
                  setReplyTo(null);
                }}
                loading={mailbox.isLoading}
                error={mailbox.error}
                onRetry={() => void mailbox.refetch()}
                onCompose={() => openCompose()}
              />
            ) : panel === "agents" ? (
              <AgentDirectory
                endpoints={endpoints}
                loading={endpointsQuery.isLoading}
                error={endpointsQuery.error}
                onRetry={() => void endpointsQuery.refetch()}
                onMessage={(target) => openCompose(target.key)}
                onWithdraw={handleWithdraw}
                withdrawingId={withdrawEndpoint.isPending ? (withdrawEndpoint.variables ?? null) : null}
                ownIdentityId={identity?.id}
              />
            ) : (
              <TopicManager
                topics={topics}
                loading={topicsQuery.isLoading}
                error={topicsQuery.error}
                onRetry={() => void topicsQuery.refetch()}
                onSubscribe={handleSubscribe}
                onUnsubscribe={handleUnsubscribe}
                subscribing={subscribeTopic.isPending}
                unsubscribingTopic={unsubscribeTopic.isPending ? (unsubscribeTopic.variables ?? null) : null}
              />
            )}
          </div>
        </aside>

        <div className={cn("min-h-0 overflow-hidden", selected ? "block" : "hidden lg:block")}>
          <MessageThread
            conversation={selected}
            workspaceId={workspaceId}
            onlineEndpoints={endpoints}
            ackPendingId={ackMessage.isPending ? (ackMessage.variables ?? null) : null}
            onAck={handleAck}
            onReply={(item) => {
              setReplyTo(item);
              setSelectedKey(item.conversationKey);
            }}
            onBack={() => setSelectedKey(null)}
            onCompose={() => openCompose()}
            composer={
              selected ? (
                <ComposeMessage
                  key={`${selected.key}:${replyTo?.key ?? "new"}`}
                  targets={threadTargets}
                  replyTo={replyTo && replyTo.conversationKey === selected.key ? replyTo : null}
                  defaultTaskId={replyTo?.taskId}
                  defaultCorrelationId={replyTo?.correlationId}
                  compact
                  submitLabel="Send"
                  onSend={handleSend}
                />
              ) : null
            }
          />
        </div>
      </div>

      <Dialog open={composeOpen} onClose={() => setComposeOpen(false)} title="New message" widthClassName="max-w-lg">
        <ComposeMessage
          key={`compose:${composeNonce}`}
          targets={targets}
          initialTargetKey={composeTargetKey}
          onSend={async (value) => {
            const reset = await handleSend(value);
            setComposeOpen(false);
            return reset;
          }}
          submitLabel="Send"
        />
      </Dialog>
    </div>
  );
}
