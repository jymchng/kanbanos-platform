// Per-user template favorites and recently used ids. Stored locally next to
// the other board UI preferences; corrupt entries fall back to empty lists.

export interface TemplatePreferences {
  favorites: string[];
  recent: string[];
}

export interface TemplatePreferenceStorage {
  getItem(key: string): string | null;
  setItem(key: string, value: string): void;
}

export const MAX_RECENT_TEMPLATES = 6;
const STORAGE_PREFIX = "kanbanos_board_template_prefs:";

export function templatePreferencesKey(identityId: string): string {
  return `${STORAGE_PREFIX}${identityId || "anonymous"}`;
}

export function emptyTemplatePreferences(): TemplatePreferences {
  return { favorites: [], recent: [] };
}

function stringList(value: unknown, limit = Number.MAX_SAFE_INTEGER): string[] {
  if (!Array.isArray(value)) return [];
  const out: string[] = [];
  for (const item of value) {
    if (typeof item !== "string" || item === "" || out.includes(item)) continue;
    out.push(item);
    if (out.length >= limit) break;
  }
  return out;
}

export function normalizeTemplatePreferences(value: unknown): TemplatePreferences {
  if (!value || typeof value !== "object") return emptyTemplatePreferences();
  const raw = value as Record<string, unknown>;
  return {
    favorites: stringList(raw.favorites),
    recent: stringList(raw.recent, MAX_RECENT_TEMPLATES),
  };
}

export function readTemplatePreferences(
  storage: TemplatePreferenceStorage | null,
  identityId: string,
): TemplatePreferences {
  if (!storage) return emptyTemplatePreferences();
  try {
    const raw = storage.getItem(templatePreferencesKey(identityId));
    if (!raw) return emptyTemplatePreferences();
    return normalizeTemplatePreferences(JSON.parse(raw) as unknown);
  } catch {
    return emptyTemplatePreferences();
  }
}

export function writeTemplatePreferences(
  storage: TemplatePreferenceStorage | null,
  identityId: string,
  preferences: TemplatePreferences,
): void {
  if (!storage) return;
  try {
    storage.setItem(templatePreferencesKey(identityId), JSON.stringify(preferences));
  } catch {
    // Preferences stay in memory for this session.
  }
}

export function toggleTemplateFavorite(preferences: TemplatePreferences, templateId: string): TemplatePreferences {
  const favorites = preferences.favorites.includes(templateId)
    ? preferences.favorites.filter((id) => id !== templateId)
    : [...preferences.favorites, templateId];
  return { ...preferences, favorites };
}

/** Moves an id to the front of the recent list, capped and de-duplicated. */
export function recordTemplateUsed(preferences: TemplatePreferences, templateId: string): TemplatePreferences {
  const recent = [templateId, ...preferences.recent.filter((id) => id !== templateId)].slice(
    0,
    MAX_RECENT_TEMPLATES,
  );
  return { ...preferences, recent };
}
