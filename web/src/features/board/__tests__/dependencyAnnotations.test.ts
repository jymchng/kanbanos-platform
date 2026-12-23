import { beforeEach, describe, expect, it } from "vitest";
import {
  addGraphReply,
  deleteGraphReply,
  annotationsFor,
  createGraphReply,
  createGraphAnnotation,
  annotationAuthors,
  deleteGraphAnnotation,
  emptyAnnotationFilters,
  filterAnnotations,
  loadGraphAnnotations,
  persistGraphAnnotations,
  replyCount,
  setGraphAnnotationResolved,
  updateGraphAnnotation,
  updateGraphReply,
  visibleAnnotationThreads,
} from "../dependencyAnnotations";

describe("dependencyAnnotations", () => {
  beforeEach(() => localStorage.clear());

  it("adds, edits and deletes a note", () => {
    const note = createGraphAnnotation("b1", "node", "t1", "  first pass  ", "2026-01-01T00:00:00Z", "n1");
    expect(note.text).toBe("first pass");
    expect(annotationsFor([note], "node", "t1")).toEqual([note]);
    expect(annotationsFor([note], "edge", "t1")).toEqual([]);

    const edited = updateGraphAnnotation([note], "n1", "updated", "2026-01-02T00:00:00Z");
    expect(edited[0].text).toBe("updated");
    expect(edited[0].updatedAt).toBe("2026-01-02T00:00:00Z");
    expect(edited[0].createdAt).toBe("2026-01-01T00:00:00Z");

    expect(deleteGraphAnnotation(edited, "n1")).toEqual([]);
  });

  it("persists per board and survives a reload", () => {
    const note = createGraphAnnotation("b1", "edge", "t1->t2", "check this link", "2026-01-01T00:00:00Z", "n1");
    persistGraphAnnotations("b1", [note]);
    persistGraphAnnotations("b2", []);
    expect(loadGraphAnnotations("b1")).toEqual([note]);
    expect(loadGraphAnnotations("b2")).toEqual([]);
  });

  it("drops malformed stored notes", () => {
    localStorage.setItem(
      "kanbanos:graph-annotations:b1",
      JSON.stringify([
        { id: "ok", boardId: "b1", targetType: "node", targetId: "t1", text: "keep" },
        { id: "ok", boardId: "b1", targetType: "node", targetId: "t2", text: "duplicate id" },
        { id: "bad", boardId: "b1", targetType: "node", targetId: "t2", text: "  " },
        "nope",
      ]),
    );
    expect(loadGraphAnnotations("b1").map((note) => note.id)).toEqual(["ok"]);
  });
});

describe("annotation filters", () => {
  const notes = [
    createGraphAnnotation("b1", "node", "t1", "needs the API", "2026-01-01T10:00:00Z", "n1", "u1", "Ada"),
    createGraphAnnotation("b1", "edge", "t1->t2", "API contract check", "2026-01-12T10:00:00Z", "n2", "u2", "Grace"),
    createGraphAnnotation("b1", "node", "t3", "unrelated", "2026-01-20T10:00:00Z", "n3", "u1", "Ada"),
  ];

  it("returns nothing for an empty note list", () => {
    expect(filterAnnotations([], emptyAnnotationFilters())).toEqual([]);
  });

  it("combines text, author, date and target filters", () => {
    expect(filterAnnotations(notes, { search: "api", authorId: "u2", since: "2026-01-10", targetType: "edge", includeResolved: false })).toEqual([
      notes[1],
    ]);
    expect(filterAnnotations(notes, { ...emptyAnnotationFilters(), authorId: "u1" })).toEqual([notes[0], notes[2]]);
    expect(filterAnnotations(notes, { ...emptyAnnotationFilters(), targetType: "node" })).toEqual([notes[0], notes[2]]);
  });

  it("returns nothing when no note matches", () => {
    expect(filterAnnotations(notes, { ...emptyAnnotationFilters(), search: "missing" })).toEqual([]);
    expect(filterAnnotations(notes, { ...emptyAnnotationFilters(), since: "2027-01-01" })).toEqual([]);
  });

  it("lists unique authors", () => {
    expect(annotationAuthors(notes)).toEqual([
      { id: "u1", name: "Ada" },
      { id: "u2", name: "Grace" },
    ]);
  });
});

describe("graph note replies", () => {
  it("persists replies and resolved state per board", () => {
    const note = createGraphAnnotation("b1", "node", "t1", "root", "2026-01-01T00:00:00Z", "n1", "u1", "Alice");
    const replied = addGraphReply([note], "n1", createGraphReply("agreed", "2026-01-02T00:00:00Z", "r1", "u2", "Bob"));
    expect(replyCount(replied[0])).toBe(1);
    expect(replied[0].replies[0]).toMatchObject({ text: "agreed", authorName: "Bob" });

    const resolved = setGraphAnnotationResolved(replied, "n1", true, "2026-01-03T00:00:00Z");
    expect(resolved[0].resolved).toBe(true);
    expect(resolved[0].resolvedAt).toBe("2026-01-03T00:00:00Z");

    persistGraphAnnotations("b1", resolved);
    const reloaded = loadGraphAnnotations("b1");
    expect(reloaded[0].replies).toHaveLength(1);
    expect(reloaded[0].resolved).toBe(true);
  });

  it("ignores empty replies", () => {
    const note = createGraphAnnotation("b1", "node", "t1", "root", "2026-01-01T00:00:00Z", "n1");
    expect(addGraphReply([note], "n1", createGraphReply("   ", "2026-01-02T00:00:00Z", "r1"))).toEqual([note]);
  });

  it("sanitizes malformed replies", () => {
    localStorage.setItem(
      "kanbanos:graph-annotations:b1",
      JSON.stringify([
        {
          id: "n1", boardId: "b1", targetType: "node", targetId: "t1", text: "root",
          replies: [
            { id: "r1", text: "keep" },
            { id: "r1", text: "duplicate" },
            { id: "r2", text: "  " },
            "nope",
          ],
        },
      ]),
    );
    expect(loadGraphAnnotations("b1")[0].replies.map((reply) => reply.id)).toEqual(["r1"]);
  });

  it("hides resolved threads unless show-resolved is on", () => {
    const open = createGraphAnnotation("b1", "node", "t1", "open", "2026-01-01T00:00:00Z", "n1");
    const resolved = setGraphAnnotationResolved(
      [createGraphAnnotation("b1", "node", "t1", "done", "2026-01-01T00:00:00Z", "n2")],
      "n2",
      true,
    )[0];
    const filters = emptyAnnotationFilters();
    expect(filterAnnotations([open, resolved], filters).map((note) => note.id)).toEqual(["n1"]);
    expect(
      filterAnnotations([open, resolved], { ...filters, includeResolved: true }).map((note) => note.id),
    ).toEqual(["n1", "n2"]);
  });
});

describe("visibleAnnotationThreads", () => {
  it("hides resolved threads unless they are requested", () => {
    const open = createGraphAnnotation("b1", "node", "t1", "open", "2026-01-01T00:00:00Z", "n1");
    const resolved = setGraphAnnotationResolved(
      [createGraphAnnotation("b1", "node", "t1", "done", "2026-01-01T00:00:00Z", "n2")],
      "n2",
      true,
    )[0];
    expect(visibleAnnotationThreads([open, resolved], false)).toEqual([open]);
    expect(visibleAnnotationThreads([open, resolved], true)).toEqual([open, resolved]);
  });
});

describe("reply editing", () => {
  it("updates and deletes a reply", () => {
    const note = createGraphAnnotation("b1", "node", "t1", "root", "2026-01-01T00:00:00Z", "n1");
    const replied = addGraphReply([note], "n1", createGraphReply("first", "2026-01-02T00:00:00Z", "r1"));

    const edited = updateGraphReply(replied, "n1", "r1", "  second  ", "2026-01-03T00:00:00Z");
    expect(edited[0].replies[0].text).toBe("second");
    expect(edited[0].updatedAt).toBe("2026-01-03T00:00:00Z");

    expect(deleteGraphReply(edited, "n1", "r1")[0].replies).toEqual([]);
  });
});
