/**
 * Pure helpers for the agent messaging console.
 *
 * The mailbox endpoint only returns messages the caller has not acknowledged,
 * and there is no sent-message history endpoint. The page therefore keeps
 * acknowledged messages and the receipts of what it sent for the life of the
 * view, and these helpers fold all three sources into one conversation model.
 */
import type {
  AgentEndpoint,
  AgentMessage,
  AgentMessageKind,
  AgentMessageReceipt,
  AgentMessageTarget,
  AgentTopic,
} from "@/lib/api";

export type DeliveryState = "unread" | "acknowledged" | "sent";
export type ConversationKind = "agent" | "topic";
export type BodyMode = "text" | "json";

export interface AcknowledgedMessage {
  message: AgentMessage;
  ackedAt: string;
}

/** One message in a thread, normalised across the mailbox, the archive and the outbox. */
export interface ThreadItem {
  key: string;
  conversationKey: string;
  conversationKind: ConversationKind;
  conversationId: string;
  conversationTitle: string;
  conversationUsername?: string;
  conversationIdentityType?: string;
  direction: "in" | "out";
  kind: AgentMessageKind;
  body: unknown;
  createdAt: string;
  state: DeliveryState;
  senderLabel: string;
  senderUsername?: string;
  topic?: string;
  seq?: number;
  messageId?: string;
  replyTo?: string;
  taskId?: string;
  correlationId?: string;
  recipients?: number;
  skipped?: number;
  duplicate?: boolean;
  ackedAt?: string;
}

/** A message this view sent, kept locally because the API exposes no sent list. */
export interface SentRecord {
  receipt: AgentMessageReceipt;
  target: AgentMessageTarget;
  peerKey: string;
  peerId: string;
  peerTitle: string;
  peerUsername?: string;
  peerIdentityType?: string;
  kind: AgentMessageKind;
  body: unknown;
  replyTo?: string;
  taskId?: string;
  correlationId?: string;
  sentAt: string;
}

export interface Conversation {
  key: string;
  kind: ConversationKind;
  id: string;
  title: string;
  username?: string;
  identityType?: string;
  items: ThreadItem[];
  unread: number;
  latest: ThreadItem;
}

/** One option in the compose target picker. */
export interface ComposeTarget {
  key: string;
  group: "Agents" | "Topics";
  target: AgentMessageTarget;
  /** Conversation this target belongs to, so the sent message lands in the right thread. */
  peerKey: string;
  peerId: string;
  title: string;
  username?: string;
  identityType?: string;
}

export interface ComposeValue {
  target: ComposeTarget;
  kind: AgentMessageKind;
  body: unknown;
  replyTo?: string;
  taskId?: string;
  correlationId?: string;
  idempotencyKey: string;
}

export interface BuildConversationsInput {
  inbox: AgentMessage[];
  acknowledged: AcknowledgedMessage[];
  sent: SentRecord[];
}

const UUID_RE = /^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/i;

export function isUuid(value: string): boolean {
  return UUID_RE.test(value.trim());
}

export function conversationKeyOf(message: AgentMessage): string {
  return message.topic ? `topic:${message.topic}` : `agent:${message.sender.identity_id}`;
}

export function parseConversationKey(key: string): { kind: ConversationKind; id: string } {
  if (key.startsWith("topic:")) return { kind: "topic", id: key.slice("topic:".length) };
  return { kind: "agent", id: key.slice("agent:".length) };
}

export function partyTitle(party: { display_name?: string; username?: string; identity_id?: string }): string {
  return party.display_name?.trim() || party.username?.trim() || shortLabel(party.identity_id) || "Unknown agent";
}

export function shortLabel(value?: string | null): string {
  if (!value) return "";
  return value.length > 8 ? value.slice(0, 8) : value;
}

/** A target that names exactly one recipient, as the API requires. */
export function targetOfConversation(conversation: Pick<Conversation, "kind" | "id">): AgentMessageTarget {
  return conversation.kind === "topic" ? { topic: conversation.id } : { identity_id: conversation.id };
}

export function taskHref(workspaceId: string | null | undefined, taskId: string | undefined): string | null {
  if (!workspaceId || !taskId) return null;
  return `/workspaces/${workspaceId}/tasks?task=${taskId}`;
}

// ---------------------------------------------------------------- normalise

function incomingItem(message: AgentMessage, state: DeliveryState, ackedAt?: string): ThreadItem {
  const key = conversationKeyOf(message);
  const { kind, id } = parseConversationKey(key);
  const topic = message.topic;
  return {
    key: `in:${message.id}`,
    conversationKey: key,
    conversationKind: kind,
    conversationId: id,
    conversationTitle: topic ? `#${topic}` : partyTitle(message.sender),
    conversationUsername: topic ? undefined : message.sender.username,
    conversationIdentityType: topic ? undefined : message.sender.type,
    direction: "in",
    kind: message.kind,
    body: message.body,
    createdAt: message.created_at,
    state,
    senderLabel: partyTitle(message.sender),
    senderUsername: message.sender.username,
    topic,
    seq: message.seq,
    messageId: message.id,
    replyTo: message.reply_to,
    taskId: message.task_id,
    correlationId: message.correlation_id,
    ackedAt,
  };
}

function sentItem(record: SentRecord): ThreadItem {
  const { kind, id } = parseConversationKey(record.peerKey);
  return {
    key: `out:${record.receipt.id}`,
    conversationKey: record.peerKey,
    conversationKind: kind,
    conversationId: id,
    conversationTitle: record.peerTitle,
    conversationUsername: record.peerUsername,
    conversationIdentityType: record.peerIdentityType,
    direction: "out",
    kind: record.kind,
    body: record.body,
    createdAt: record.sentAt,
    state: "sent",
    senderLabel: "You",
    topic: kind === "topic" ? id : undefined,
    replyTo: record.replyTo,
    taskId: record.taskId,
    correlationId: record.correlationId,
    recipients: record.receipt.recipients,
    skipped: record.receipt.skipped,
    duplicate: record.receipt.duplicate,
  };
}

function byTime(a: ThreadItem, b: ThreadItem): number {
  const delta = new Date(a.createdAt).getTime() - new Date(b.createdAt).getTime();
  if (delta !== 0 && !Number.isNaN(delta)) return delta;
  return (a.seq ?? 0) - (b.seq ?? 0);
}

/** Fold the mailbox, the acknowledged archive and the outbox into conversations. */
export function buildConversations({ inbox, acknowledged, sent }: BuildConversationsInput): Conversation[] {
  const items: ThreadItem[] = [
    ...inbox.map((message) => incomingItem(message, "unread")),
    ...acknowledged.map(({ message, ackedAt }) => incomingItem(message, "acknowledged", ackedAt)),
    ...sent.map(sentItem),
  ];

  const groups = new Map<string, ThreadItem[]>();
  for (const item of items) {
    const group = groups.get(item.conversationKey);
    if (group) group.push(item);
    else groups.set(item.conversationKey, [item]);
  }

  const conversations: Conversation[] = [];
  for (const [key, group] of groups) {
    group.sort(byTime);
    const first = group[0];
    const latest = group[group.length - 1];
    conversations.push({
      key,
      kind: first.conversationKind,
      id: first.conversationId,
      title: first.conversationTitle,
      username: first.conversationUsername,
      identityType: first.conversationIdentityType,
      items: group,
      unread: group.filter((item) => item.state === "unread").length,
      latest,
    });
  }

  conversations.sort((a, b) => byTime(b.latest, a.latest));
  return conversations;
}

/** Unique task ids mentioned by a conversation, newest message first. */
export function taskIdsOf(conversation: Conversation | null): string[] {
  if (!conversation) return [];
  const seen = new Set<string>();
  const ids: string[] = [];
  for (const item of [...conversation.items].reverse()) {
    if (item.taskId && !seen.has(item.taskId)) {
      seen.add(item.taskId);
      ids.push(item.taskId);
    }
  }
  return ids;
}

// ---------------------------------------------------------------- bodies

export function previewOf(body: unknown, limit = 90): string {
  let text = "";
  if (typeof body === "string") {
    text = body;
  } else if (body && typeof body === "object" && !Array.isArray(body) && "text" in body) {
    const value = (body as { text?: unknown }).text;
    text = typeof value === "string" ? value : JSON.stringify(value ?? "");
  } else if (body === null || body === undefined) {
    text = "";
  } else {
    text = JSON.stringify(body) ?? "";
  }
  const collapsed = text.replace(/\s+/g, " ").trim();
  return collapsed.length > limit ? `${collapsed.slice(0, limit - 1)}…` : collapsed;
}

export interface BodyView {
  kind: "text" | "json" | "empty";
  text: string;
}

/** How to render a message body: strings as prose, everything else as JSON. */
export function formatBody(body: unknown): BodyView {
  if (body === null || body === undefined || body === "") return { kind: "empty", text: "" };
  if (typeof body === "string") return { kind: "text", text: body };
  try {
    return { kind: "json", text: JSON.stringify(body, null, 2) ?? "" };
  } catch {
    return { kind: "text", text: String(body) };
  }
}

export type ParseResult = { ok: true; value: unknown } | { ok: false; error: string };

/** Turn the compose editor into the JSON value the API sends as `body`. */
export function parseComposeBody(mode: BodyMode, raw: string): ParseResult {
  const trimmed = raw.trim();
  if (!trimmed) return { ok: false, error: "Write a message first." };
  if (mode === "text") return { ok: true, value: raw.trim() };
  try {
    return { ok: true, value: JSON.parse(trimmed) };
  } catch {
    return { ok: false, error: "Body is not valid JSON." };
  }
}

/** UTF-8 size of the value that would be sent, for the 64 KiB limit. */
export function bodyByteLength(value: unknown): number {
  try {
    const text = JSON.stringify(value) ?? "";
    if (typeof TextEncoder !== "undefined") return new TextEncoder().encode(text).length;
    return text.length;
  } catch {
    return 0;
  }
}

export function newIdempotencyKey(): string {
  if (typeof crypto !== "undefined" && typeof crypto.randomUUID === "function") {
    return crypto.randomUUID();
  }
  return `msg-${Date.now().toString(36)}-${Math.random().toString(36).slice(2, 10)}`;
}

// ---------------------------------------------------------------- compose targets

export interface BuildTargetsInput {
  endpoints: AgentEndpoint[];
  topics: AgentTopic[];
  conversations: Conversation[];
}

/** The agents and topics a message can be addressed to. */
export function buildComposeTargets({ endpoints, topics, conversations }: BuildTargetsInput): ComposeTarget[] {
  const identities = new Map<string, ComposeTarget>();
  const topicTargets = new Map<string, ComposeTarget>();

  for (const endpoint of endpoints) {
    if (identities.has(endpoint.identity_id)) continue;
    identities.set(endpoint.identity_id, {
      key: `identity:${endpoint.identity_id}`,
      group: "Agents",
      target: { identity_id: endpoint.identity_id },
      peerKey: `agent:${endpoint.identity_id}`,
      peerId: endpoint.identity_id,
      title: partyTitle(endpoint),
      username: endpoint.username,
      identityType: endpoint.identity_type,
    });
  }

  for (const conversation of conversations) {
    if (conversation.kind === "topic") {
      if (topicTargets.has(conversation.id)) continue;
      topicTargets.set(conversation.id, {
        key: `topic:${conversation.id}`,
        group: "Topics",
        target: { topic: conversation.id },
        peerKey: conversation.key,
        peerId: conversation.id,
        title: `#${conversation.id}`,
      });
      continue;
    }
    if (identities.has(conversation.id)) continue;
    identities.set(conversation.id, {
      key: `identity:${conversation.id}`,
      group: "Agents",
      target: { identity_id: conversation.id },
      peerKey: conversation.key,
      peerId: conversation.id,
      title: conversation.title,
      username: conversation.username,
      identityType: conversation.identityType,
    });
  }

  for (const topic of topics) {
    if (topicTargets.has(topic.topic)) continue;
    topicTargets.set(topic.topic, {
      key: `topic:${topic.topic}`,
      group: "Topics",
      target: { topic: topic.topic },
      peerKey: `topic:${topic.topic}`,
      peerId: topic.topic,
      title: `#${topic.topic}`,
    });
  }

  const byTitle = (a: ComposeTarget, b: ComposeTarget) => a.title.localeCompare(b.title);
  return [...[...identities.values()].sort(byTitle), ...[...topicTargets.values()].sort(byTitle)];
}

export function targetKeyOf(target: AgentMessageTarget): string | null {
  if (target.identity_id) return `identity:${target.identity_id}`;
  if (target.topic) return `topic:${target.topic}`;
  if (target.endpoint_id) return `endpoint:${target.endpoint_id}`;
  return null;
}
