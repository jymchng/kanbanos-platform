import { describe, expect, it } from "vitest";
import {
  MAX_RECENT_TEMPLATES,
  emptyTemplatePreferences,
  normalizeTemplatePreferences,
  readTemplatePreferences,
  recordTemplateUsed,
  templatePreferencesKey,
  toggleTemplateFavorite,
  writeTemplatePreferences,
  type TemplatePreferenceStorage,
} from "./templatePreferences";

function memoryStorage(initial: Record<string, string> = {}): TemplatePreferenceStorage & {
  data: Record<string, string>;
} {
  const data = { ...initial };
  return {
    data,
    getItem: (key) => data[key] ?? null,
    setItem: (key, value) => {
      data[key] = value;
    },
  };
}

describe("template preferences", () => {
  it("toggles favorites and keeps recently used newest first, capped", () => {
    let prefs = toggleTemplateFavorite(emptyTemplatePreferences(), "a");
    expect(prefs.favorites).toEqual(["a"]);
    prefs = toggleTemplateFavorite(prefs, "a");
    expect(prefs.favorites).toEqual([]);

    for (const id of ["a", "b", "c", "d", "e", "f", "g"]) prefs = recordTemplateUsed(prefs, id);
    expect(prefs.recent).toHaveLength(MAX_RECENT_TEMPLATES);
    expect(prefs.recent[0]).toBe("g");
    prefs = recordTemplateUsed(prefs, "d");
    expect(prefs.recent[0]).toBe("d");
    expect(prefs.recent.filter((id) => id === "d")).toHaveLength(1);
  });

  it("persists per identity", () => {
    const storage = memoryStorage();
    writeTemplatePreferences(storage, "user-1", { favorites: ["a"], recent: ["a"] });
    expect(readTemplatePreferences(storage, "user-1")).toEqual({ favorites: ["a"], recent: ["a"] });
    expect(readTemplatePreferences(storage, "user-2")).toEqual(emptyTemplatePreferences());
    expect(storage.data[templatePreferencesKey("user-1")]).toContain('"a"');
  });

  it("falls back on corrupt or unexpected storage", () => {
    const storage = memoryStorage({ [templatePreferencesKey("user-1")]: "{broken" });
    expect(readTemplatePreferences(storage, "user-1")).toEqual(emptyTemplatePreferences());
    expect(normalizeTemplatePreferences({ favorites: ["a", 2, "a"], recent: ["b", "b", null] })).toEqual({
      favorites: ["a"],
      recent: ["b"],
    });
    expect(normalizeTemplatePreferences("nope")).toEqual(emptyTemplatePreferences());
  });
});
