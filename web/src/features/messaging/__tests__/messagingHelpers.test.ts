import { describe, expect, it } from "vitest";
import type { AgentEndpoint, AgentMessage, AgentMessageReceipt, AgentTopic } from "@/lib/api";
import {
  bodyByteLength,
  buildComposeTargets,
  buildConversations,
  conversationKeyOf,
  formatBody,
  isUuid,
  parseComposeBody,
  previewOf,
  taskHref,
  taskIdsOf,
  type SentRecord,
} from "../messagingHelpers";

function message(overrides: Partial<AgentMessage> = {}): AgentMessage {
  return {
    id: "m1",
    seq: 1,
    kind: "request",
    sender: { identity_id: "id-a", username: "atlas", display_name: "Atlas", type: "agent" },
    body: "hello",
    created_at: "2026-12-22T10:00:00Z",
    expires_at: "2026-12-23T10:00:00Z",
    ...overrides,
  };
}

function endpoint(overrides: Partial<AgentEndpoint> = {}): AgentEndpoint {
  return {
    id: "e1",
    tenant_id: "t1",
    identity_id: "id-a",
    identity_type: "agent",
    username: "atlas",
    display_name: "Atlas",
    kind: "relay",
    address: "",
    host_id: "build-1",
    session_label: "main",
    capabilities: ["go"],
    created_at: "2026-12-22T09:00:00Z",
    renewed_at: "2026-12-22T09:59:00Z",
    expires_at: "2026-12-22T10:01:00Z",
    ...overrides,
  };
}

const receipt: AgentMessageReceipt = {
  id: "r1",
  created_at: "2026-12-22T10:10:00Z",
  expires_at: "2026-12-23T10:10:00Z",
  recipients: 1,
  skipped: 0,
  duplicate: false,
};

function sentRecord(overrides: Partial<SentRecord> = {}): SentRecord {
  return {
    receipt,
    target: { identity_id: "id-a" },
    peerKey: "agent:id-a",
    peerId: "id-a",
    peerTitle: "Atlas",
    peerUsername: "atlas",
    peerIdentityType: "agent",
    kind: "request",
    body: "outgoing",
    sentAt: "2026-12-22T10:10:00Z",
    ...overrides,
  };
}

describe("conversationKeyOf", () => {
  it("groups direct messages by sender identity and topic messages by topic", () => {
    expect(conversationKeyOf(message())).toBe("agent:id-a");
    expect(conversationKeyOf(message({ topic: "builds" }))).toBe("topic:builds");
  });
});

describe("buildConversations", () => {
  it("groups by sender, counts unread and orders the newest conversation first", () => {
    const conversations = buildConversations({
      inbox: [
        message({ id: "m1", seq: 1, created_at: "2026-12-22T10:00:00Z" }),
        message({ id: "m2", seq: 2, created_at: "2026-12-22T10:05:00Z", body: "two" }),
        message({
          id: "m3",
          seq: 3,
          created_at: "2026-12-22T10:04:00Z",
          sender: { identity_id: "id-b", username: "bolt", display_name: "Bolt", type: "agent" },
        }),
      ],
      acknowledged: [],
      sent: [],
    });

    expect(conversations.map((conversation) => conversation.id)).toEqual(["id-a", "id-b"]);
    expect(conversations[0].unread).toBe(2);
    expect(conversations[0].items.map((item) => item.messageId)).toEqual(["m1", "m2"]);
    expect(conversations[0].latest.body).toBe("two");
  });

  it("keeps an acknowledged message in the thread and marks its state", () => {
    const [conversation] = buildConversations({
      inbox: [message({ id: "m2", seq: 2 })],
      acknowledged: [{ message: message({ id: "m1", seq: 1 }), ackedAt: "2026-12-22T10:02:00Z" }],
      sent: [],
    });

    expect(conversation.items).toHaveLength(2);
    expect(conversation.unread).toBe(1);
    expect(conversation.items[0].state).toBe("acknowledged");
    expect(conversation.items[0].ackedAt).toBe("2026-12-22T10:02:00Z");
    expect(conversation.items[1].state).toBe("unread");
  });

  it("separates topic messages and titles them with the topic", () => {
    const [conversation] = buildConversations({
      inbox: [message({ id: "m1", topic: "builds" })],
      acknowledged: [],
      sent: [],
    });

    expect(conversation.key).toBe("topic:builds");
    expect(conversation.kind).toBe("topic");
    expect(conversation.title).toBe("#builds");
  });

  it("joins an outgoing receipt to the same conversation as its recipient", () => {
    const [conversation] = buildConversations({
      inbox: [message({ id: "m1" })],
      acknowledged: [],
      sent: [sentRecord()],
    });

    expect(conversation.items).toHaveLength(2);
    expect(conversation.latest.direction).toBe("out");
    expect(conversation.latest.state).toBe("sent");
    expect(conversation.latest.recipients).toBe(1);
  });

  it("lists the task ids of a conversation newest first without duplicates", () => {
    const [conversation] = buildConversations({
      inbox: [
        message({ id: "m1", seq: 1, task_id: "task-1" }),
        message({ id: "m2", seq: 2, task_id: "task-2" }),
        message({ id: "m3", seq: 3, task_id: "task-1" }),
      ],
      acknowledged: [],
      sent: [],
    });

    expect(taskIdsOf(conversation)).toEqual(["task-1", "task-2"]);
    expect(taskIdsOf(null)).toEqual([]);
  });
});

describe("previewOf", () => {
  it("reads strings, text objects and structured bodies", () => {
    expect(previewOf("  hello\n world ")).toBe("hello world");
    expect(previewOf({ text: "from a field" })).toBe("from a field");
    expect(previewOf({ question: "why" })).toBe('{"question":"why"}');
    expect(previewOf(null)).toBe("");
  });

  it("truncates long previews with an ellipsis", () => {
    const preview = previewOf("x".repeat(200), 10);
    expect(preview).toHaveLength(10);
    expect(preview.endsWith("…")).toBe(true);
  });
});

describe("formatBody", () => {
  it("renders strings as text and structures as JSON", () => {
    expect(formatBody("plain")).toEqual({ kind: "text", text: "plain" });
    expect(formatBody({ a: 1 })).toEqual({ kind: "json", text: '{\n  "a": 1\n}' });
    expect(formatBody(null).kind).toBe("empty");
  });
});

describe("parseComposeBody", () => {
  it("trims text and parses JSON", () => {
    expect(parseComposeBody("text", "  hi  ")).toEqual({ ok: true, value: "hi" });
    expect(parseComposeBody("json", '{"n": 2}')).toEqual({ ok: true, value: { n: 2 } });
  });

  it("rejects empty input and invalid JSON", () => {
    expect(parseComposeBody("text", "   ")).toEqual({ ok: false, error: "Write a message first." });
    expect(parseComposeBody("json", "{oops")).toEqual({ ok: false, error: "Body is not valid JSON." });
  });
});

describe("buildComposeTargets", () => {
  it("lists each agent once and adds topics from subscriptions and conversations", () => {
    const topics: AgentTopic[] = [{ topic: "builds", created_at: "2026-12-22T09:00:00Z" }];
    const conversations = buildConversations({
      inbox: [message({ id: "m1", topic: "alerts" })],
      acknowledged: [],
      sent: [],
    });
    const targets = buildComposeTargets({
      endpoints: [endpoint(), endpoint({ id: "e2", session_label: "second" })],
      topics,
      conversations,
    });

    expect(targets.filter((target) => target.group === "Agents")).toHaveLength(1);
    expect(targets.filter((target) => target.group === "Topics").map((target) => target.peerId)).toEqual([
      "alerts",
      "builds",
    ]);
  });

  it("adds a conversation peer that has no live endpoint", () => {
    const conversations = buildConversations({ inbox: [message()], acknowledged: [], sent: [] });
    const targets = buildComposeTargets({ endpoints: [], topics: [], conversations });
    expect(targets).toHaveLength(1);
    expect(targets[0].target).toEqual({ identity_id: "id-a" });
    expect(targets[0].title).toBe("Atlas");
  });
});

describe("small helpers", () => {
  it("validates UUIDs and builds task links", () => {
    expect(isUuid("0822af17-58c7-4f93-a20f-4ab8101ee0ef")).toBe(true);
    expect(isUuid("KOS-IMP-32")).toBe(false);
    expect(taskHref("ws-1", "task-1")).toBe("/workspaces/ws-1/tasks?task=task-1");
    expect(taskHref(null, "task-1")).toBeNull();
    expect(taskHref("ws-1", undefined)).toBeNull();
  });

  it("measures the UTF-8 size of the body value", () => {
    expect(bodyByteLength("héllo")).toBeGreaterThan(bodyByteLength("hello"));
    expect(bodyByteLength(undefined)).toBeGreaterThanOrEqual(0);
  });
});
