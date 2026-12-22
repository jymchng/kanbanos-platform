import { describe, expect, it } from "vitest";
import {
  clearTemplateDiffHistory,
  emptyTemplateDiffHistory,
  normalizeTemplateDiffHistory,
  readTemplateDiffHistory,
  recordTemplateDiff,
  reopenTemplateDiff,
  templateDiffHistoryKey,
  toggleTemplateDiffPin,
  writeTemplateDiffHistory,
  type TemplateDiffHistoryEntry,
  type TemplateDiffHistoryStorage,
} from "./templateDiffHistory";

const at = (minute: number) => `2026-01-01T00:${String(minute).padStart(2, "0")}:00Z`;

function memoryStorage(initial: Record<string, string> = {}): TemplateDiffHistoryStorage & {
  data: Record<string, string>;
} {
  const data = { ...initial };
  return {
    data,
    getItem: (key) => data[key] ?? null,
    setItem: (key, value) => {
      data[key] = value;
    },
    removeItem: (key) => {
      delete data[key];
    },
  };
}

const entry = (templateId: string, timestamp: string, pinned = false): TemplateDiffHistoryEntry => ({
  templateId,
  templateName: `Template ${templateId}`,
  version: 2,
  timestamp,
  pinned,
});

describe("template diff history", () => {
  it("keeps the newest first and moves a re-viewed template to the front", () => {
    let history: TemplateDiffHistoryEntry[] = [];
    history = recordTemplateDiff(history, { templateId: "a", templateName: "A", version: 1 }, at(1));
    history = recordTemplateDiff(history, { templateId: "b", templateName: "B", version: 1 }, at(2));
    history = recordTemplateDiff(history, { templateId: "c", templateName: "C", version: 1 }, at(3));
    expect(history.map((item) => item.templateId)).toEqual(["c", "b", "a"]);

    history = recordTemplateDiff(history, { templateId: "b", templateName: "B", version: 2 }, at(4));
    expect(history.map((item) => item.templateId)).toEqual(["b", "c", "a"]);
    expect(history[0].version).toBe(2);
    expect(history[0].timestamp).toBe(at(4));
  });

  it("caps the list but never evicts a pinned entry", () => {
    let history: TemplateDiffHistoryEntry[] = [];
    for (const [id, minute] of [["a", 1], ["b", 2], ["c", 3]] as const) {
      history = recordTemplateDiff(history, { templateId: id, templateName: id, version: 1 }, at(minute), 2);
    }
    expect(history.map((item) => item.templateId)).toEqual(["c", "b"]);

    history = toggleTemplateDiffPin(history, "b");
    history = recordTemplateDiff(history, { templateId: "d", templateName: "D", version: 1 }, at(4), 2);
    expect(history.map((item) => item.templateId)).toEqual(["d", "c", "b"]);
    expect(history.find((item) => item.templateId === "b")?.pinned).toBe(true);

    history = toggleTemplateDiffPin(history, "b", 2);
    expect(history.map((item) => item.templateId)).toEqual(["d", "c"]);
  });

  it("reopens an entry as the newest item and keeps its pin", () => {
    const history = [entry("c", at(3)), entry("b", at(2), true), entry("a", at(1))];
    const reopened = reopenTemplateDiff(history, "b", at(9));
    expect(reopened.entry?.templateId).toBe("b");
    expect(reopened.entry?.pinned).toBe(true);
    expect(reopened.entry?.timestamp).toBe(at(9));
    expect(reopened.history.map((item) => item.templateId)).toEqual(["b", "c", "a"]);

    const unknown = reopenTemplateDiff(history, "missing", at(9));
    expect(unknown.entry).toBeNull();
    expect(unknown.history).toBe(history);
  });

  it("persists per identity and survives a reload", () => {
    const storage = memoryStorage();
    const history = [entry("b", at(2), true), entry("a", at(1))];
    writeTemplateDiffHistory(storage, "user-1", history);

    expect(readTemplateDiffHistory(storage, "user-1").entries).toEqual(history);
    expect(readTemplateDiffHistory(storage, "user-2")).toEqual(emptyTemplateDiffHistory());
    expect(storage.data[templateDiffHistoryKey("user-1")]).toContain('"pinned":true');

    clearTemplateDiffHistory(storage, "user-1");
    expect(readTemplateDiffHistory(storage, "user-1").entries).toEqual([]);
  });

  it("falls back on corrupt or unexpected storage", () => {
    const corrupt = memoryStorage({ [templateDiffHistoryKey("user-1")]: "{not json" });
    expect(readTemplateDiffHistory(corrupt, "user-1")).toEqual(emptyTemplateDiffHistory());

    expect(normalizeTemplateDiffHistory({ version: 99, entries: [] })).toEqual(emptyTemplateDiffHistory());
    expect(normalizeTemplateDiffHistory("nope")).toEqual(emptyTemplateDiffHistory());
    expect(
      normalizeTemplateDiffHistory({
        version: 1,
        entries: [
          entry("a", at(1)),
          entry("a", at(2)),
          { templateId: "bad", templateName: "Bad", version: "2", timestamp: "", pinned: false },
          entry("b", at(3), true),
        ],
      }).entries.map((item) => item.templateId),
    ).toEqual(["a", "b"]);
  });
});
