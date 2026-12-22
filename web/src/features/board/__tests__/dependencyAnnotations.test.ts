import { beforeEach, describe, expect, it } from "vitest";
import {
  annotationsFor,
  createGraphAnnotation,
  deleteGraphAnnotation,
  loadGraphAnnotations,
  persistGraphAnnotations,
  updateGraphAnnotation,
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
        { id: "bad", boardId: "b1", targetType: "node", targetId: "t2", text: "  " },
        "nope",
      ]),
    );
    expect(loadGraphAnnotations("b1").map((note) => note.id)).toEqual(["ok"]);
  });
});
