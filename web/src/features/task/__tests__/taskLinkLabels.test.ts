import { describe, expect, it } from "vitest";
import { linkLabel, linkLabels } from "../taskLinkLabels";

describe("task link labels", () => {
  it("labels both directions", () => {
    expect(linkLabels("duplicates")).toEqual({ forward: "duplicates", inverse: "duplicated by" });
    expect(linkLabel("clones", "inverse")).toBe("cloned from");
    expect(linkLabel("caused_by", "forward")).toBe("caused by");
    expect(linkLabel("caused_by", "inverse")).toBe("causes");
  });

  it("keeps symmetric and unknown types usable", () => {
    expect(linkLabel("related_to", "forward")).toBe(linkLabel("related_to", "inverse"));
    expect(linkLabel("custom", "forward")).toBe("custom");
  });
});
