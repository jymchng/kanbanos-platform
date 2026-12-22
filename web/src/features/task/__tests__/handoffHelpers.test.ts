import { describe, expect, it } from "vitest";
import type { TaskHandoff } from "@/lib/api";
import {
  emptyHandoffDraft,
  handoffDraftToInput,
  handoffParty,
  isExternalLink,
  parseLines,
  sortHandoffs,
  validateHandoffDraft,
} from "../handoffHelpers";

function handoff(overrides: Partial<TaskHandoff> & { id: string; created_at: string }): TaskHandoff {
  return { summary: "handed over", ...overrides };
}

describe("sortHandoffs", () => {
  it("puts the newest first and breaks ties by id", () => {
    const sorted = sortHandoffs([
      handoff({ id: "b", created_at: "2026-01-01T00:00:00Z" }),
      handoff({ id: "a", created_at: "2026-01-01T00:00:00Z" }),
      handoff({ id: "c", created_at: "2026-02-01T00:00:00Z" }),
    ]);
    expect(sorted.map((entry) => entry.id)).toEqual(["c", "a", "b"]);
  });

  it("does not mutate the input array", () => {
    const input = [
      handoff({ id: "old", created_at: "2026-01-01T00:00:00Z" }),
      handoff({ id: "new", created_at: "2026-02-01T00:00:00Z" }),
    ];
    sortHandoffs(input);
    expect(input.map((entry) => entry.id)).toEqual(["old", "new"]);
  });
});

describe("isExternalLink", () => {
  it("accepts only http(s) URLs", () => {
    expect(isExternalLink("https://github.com/o/r/pull/12")).toBe(true);
    expect(isExternalLink(" http://example.test/doc ")).toBe(true);
    expect(isExternalLink("pr-12")).toBe(false);
    expect(isExternalLink("javascript:alert(1)")).toBe(false);
    expect(isExternalLink("docs/design.md")).toBe(false);
  });
});

describe("handoffParty", () => {
  it("combines the identity name and the role", () => {
    const nameOf = (id: string) => (id === "u1" ? "Alice" : id);
    expect(handoffParty("reviewer", "u1", nameOf)).toBe("Alice · reviewer");
  });

  it("falls back to whichever part exists", () => {
    expect(handoffParty("reviewer")).toBe("reviewer");
    expect(handoffParty(undefined, "u2")).toBe("u2");
    expect(handoffParty()).toBe("Unknown");
  });
});

describe("parseLines", () => {
  it("trims lines and drops blanks, handling CRLF", () => {
    expect(parseLines(" one \r\n\n two \n ")).toEqual(["one", "two"]);
    expect(parseLines("")).toEqual([]);
  });
});

describe("validateHandoffDraft", () => {
  it("requires a non-blank summary", () => {
    expect(validateHandoffDraft(emptyHandoffDraft())).toBe("A summary is required.");
    expect(validateHandoffDraft({ ...emptyHandoffDraft(), summary: "   " })).toBe("A summary is required.");
  });

  it("rejects a summary over the server limit", () => {
    expect(validateHandoffDraft({ ...emptyHandoffDraft(), summary: "x".repeat(5001) })).toMatch(/5000/);
    expect(validateHandoffDraft({ ...emptyHandoffDraft(), summary: "x".repeat(5000) })).toBeNull();
  });
});

describe("handoffDraftToInput", () => {
  it("trims fields and omits empty lists", () => {
    const input = handoffDraftToInput({
      fromRole: " implementation ",
      toRole: "",
      summary: " done ",
      decisions: "d1\n\n d2 ",
      artifactLinks: "",
      openQuestions: "q1",
    });
    expect(input).toEqual({
      from_role: "implementation",
      to_role: undefined,
      summary: "done",
      decisions: ["d1", "d2"],
      artifact_links: undefined,
      open_questions: ["q1"],
    });
  });
});
