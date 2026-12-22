import { fireEvent, render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { describe, expect, it, vi } from "vitest";
import { ComposeMessage } from "../ComposeMessage";
import type { ComposeTarget, ComposeValue, ThreadItem } from "../messagingHelpers";

const target: ComposeTarget = {
  key: "identity:id-a",
  group: "Agents",
  target: { identity_id: "id-a" },
  peerKey: "agent:id-a",
  peerId: "id-a",
  title: "Atlas",
  username: "atlas",
  identityType: "agent",
};

const replyTo: ThreadItem = {
  key: "in:m1",
  conversationKey: "agent:id-a",
  conversationKind: "agent",
  conversationId: "id-a",
  conversationTitle: "Atlas",
  direction: "in",
  kind: "request",
  body: "Can you review the build?",
  createdAt: "2026-12-22T10:00:00Z",
  state: "unread",
  senderLabel: "Atlas",
  seq: 1,
  messageId: "m1",
};

describe("ComposeMessage", () => {
  it("sends text mode as a JSON string to the chosen target", async () => {
    const user = userEvent.setup();
    const onSend = vi.fn(async (_value: ComposeValue) => true);
    render(<ComposeMessage targets={[target]} onSend={onSend} />);

    await user.type(screen.getByLabelText("Message"), "hello agent");
    await user.click(screen.getByRole("button", { name: "Send message" }));

    await waitFor(() => expect(onSend).toHaveBeenCalledTimes(1));
    expect(onSend.mock.calls[0][0]).toMatchObject({
      target,
      kind: "request",
      body: "hello agent",
    });
  });

  it("refuses invalid JSON without sending", async () => {
    const user = userEvent.setup();
    const onSend = vi.fn(async (_value: ComposeValue) => true);
    render(<ComposeMessage targets={[target]} onSend={onSend} />);

    await user.click(screen.getByRole("button", { name: "json" }));
    fireEvent.change(screen.getByLabelText("Message"), { target: { value: "{oops" } });
    await user.click(screen.getByRole("button", { name: "Send message" }));

    const alert = await screen.findByRole("alert");
    expect(alert.textContent).toContain("Body is not valid JSON.");
    expect(onSend).not.toHaveBeenCalled();
  });

  it("answers a message in reply mode with its id", async () => {
    const user = userEvent.setup();
    const onSend = vi.fn(async (_value: ComposeValue) => true);
    render(<ComposeMessage targets={[target]} replyTo={replyTo} onSend={onSend} />);

    expect(screen.getByText(/Replying to/)).toBeTruthy();
    expect((screen.getByLabelText("Kind") as HTMLSelectElement).value).toBe("reply");

    await user.type(screen.getByLabelText("Message"), "on it");
    await user.click(screen.getByRole("button", { name: "Send message" }));

    await waitFor(() => expect(onSend).toHaveBeenCalledTimes(1));
    expect(onSend.mock.calls[0][0]).toMatchObject({ kind: "reply", replyTo: "m1" });
  });

  it("rejects a related task that is not a UUID", async () => {
    const user = userEvent.setup();
    const onSend = vi.fn(async (_value: ComposeValue) => true);
    render(<ComposeMessage targets={[target]} onSend={onSend} />);

    await user.type(screen.getByLabelText("Message"), "with a task");
    await user.click(screen.getByText("Routing details"));
    await user.type(screen.getByLabelText("Related task"), "KOS-IMP-32");
    await user.click(screen.getByRole("button", { name: "Send message" }));

    const alert = await screen.findByRole("alert");
    expect(alert.textContent).toContain("Related task must be a UUID.");
    expect(onSend).not.toHaveBeenCalled();
  });
});
