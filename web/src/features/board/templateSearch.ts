// Search and category filtering for the template gallery. The searchable
// text includes the template metadata and the exported configuration
// (columns, state keys, views and preset names), so "review" finds a column
// or a saved view even when the description does not mention it.

import type { BoardTemplate } from "./templates";

export interface TemplateQuery {
  text: string;
  category: string; // "all" or a BoardTemplate.category
  favoritesOnly: boolean;
  favoriteIds: string[];
}

export function emptyTemplateQuery(): TemplateQuery {
  return { text: "", category: "all", favoritesOnly: false, favoriteIds: [] };
}

/** Lower-cased searchable text for one template. */
export function templateHaystack(template: BoardTemplate): string {
  const board = template.document.board;
  const parts: string[] = [
    template.name,
    template.category,
    template.description,
    board.name,
    board.description ?? "",
    board.key,
    board.workflow_key,
  ];
  for (const column of board.columns) {
    parts.push(column.key, column.label, ...(column.state_keys ?? []));
  }
  for (const view of template.document.saved_views ?? []) parts.push(view.name);
  for (const view of board.allowed_views ?? []) parts.push(view);
  return parts.join(" ").toLowerCase();
}

export function templateMatches(template: BoardTemplate, query: TemplateQuery): boolean {
  const needle = query.text.trim().toLowerCase();
  if (needle && !templateHaystack(template).includes(needle)) return false;
  if (query.category !== "all" && template.category !== query.category) return false;
  if (query.favoritesOnly && !query.favoriteIds.includes(template.id)) return false;
  return true;
}

export function filterTemplates(templates: BoardTemplate[], query: TemplateQuery): BoardTemplate[] {
  return templates.filter((template) => templateMatches(template, query));
}

/** Sorted category names, with "all" left to the caller as the default. */
export function templateCategories(templates: BoardTemplate[]): string[] {
  return Array.from(new Set(templates.map((template) => template.category))).sort((a, b) => a.localeCompare(b));
}

/** Recently used ids resolved against the current template set, newest first. */
export function recentTemplates(templates: BoardTemplate[], recentIds: string[], limit = 5): BoardTemplate[] {
  const byId = new Map(templates.map((template) => [template.id, template]));
  const out: BoardTemplate[] = [];
  for (const id of recentIds) {
    const template = byId.get(id);
    if (template && !out.some((entry) => entry.id === id)) out.push(template);
    if (out.length >= limit) break;
  }
  return out;
}
