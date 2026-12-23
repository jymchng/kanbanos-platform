import { fireEvent, render, screen } from "@testing-library/react";
import { describe, expect, it, vi } from "vitest";
import { NoteText } from "../NoteText";
import { activeMentionQuery, completeMention, parseNoteTokens } from "../noteLinks";

describe("noteLinks", () => {
  it("parses mentions, card links and surrounding text", () => {
    expect(parseNoteTokens("hi @ada and #12!")).toEqual([
      { kind: "text", text: "hi " },
      { kind: "mention", raw: "@ada", username: "ada" },
      { kind: "text", text: " and " },
      { kind: "card", raw: "#12", number: 12 },
      { kind: "text", text: "!" },
    ]);
  });

  it("detects and completes the trailing mention query", () => {
    expect(activeMentionQuery("note @ad")).toBe("ad");
    expect(activeMentionQuery("note @")).toBe("");
    expect(activeMentionQuery("email a@b")).toBeNull();
    expect(completeMention("note @ad", "ada")).toBe("note @ada ");
  });

  it("renders resolved mentions and cards as navigating chips", () => {
    const onMention = vi.fn();
    const onCard = vi.fn();
    render(
      <NoteText
        text="ping @ada about #12"
        mentionOf={() => ({ id: "u1", username: "ada", displayName: "Ada Lovelace" })}
        cardOf={() => ({ id: "t12", number: 12, title: "Twelve" })}
        onMention={onMention}
        onCard={onCard}
      />,
    );
    fireEvent.click(screen.getByRole("button", { name: "Mention Ada Lovelace" }));
    fireEvent.click(screen.getByRole("button", { name: "Open card #12: Twelve" }));
    expect(onMention).toHaveBeenCalledWith({ id: "u1", username: "ada", displayName: "Ada Lovelace" });
    expect(onCard).toHaveBeenCalledWith({ id: "t12", number: 12, title: "Twelve" });
  });

  it("renders deleted or unknown targets safely", () => {
    render(<NoteText text="@ghost #999" />);
    expect(screen.getByText("@ghost").getAttribute("aria-disabled")).toBe("true");
    expect(screen.getByText("#999").getAttribute("aria-disabled")).toBe("true");
    expect(screen.queryByRole("button", { name: "Unknown user @ghost" })).toBeNull();
    expect(screen.queryByRole("button", { name: "Card #999 unavailable" })).toBeNull();
  });
});
