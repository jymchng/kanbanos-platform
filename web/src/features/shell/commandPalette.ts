export interface CommandItem {
  id: string;
  label: string;
  group: string;
  /** Small right-aligned context label, such as a board key or task state. */
  hint?: string;
  /** Extra terms the fuzzy search should match in addition to the label. */
  keywords?: string[];
  shortcut?: string;
  /** Warm the destination's data when the row is hovered or focused. */
  prefetch?: () => void;
  run: () => void;
}

export interface CommandGroup {
  name: string;
  items: CommandItem[];
}

/**
 * Subsequence fuzzy score: higher is better, null means no match.
 * A direct substring match always outranks a scattered subsequence.
 */
export function fuzzyScore(query: string, text: string): number | null {
  const needle = query.trim().toLowerCase();
  const haystack = text.toLowerCase();
  if (!needle) return 0;

  const direct = haystack.indexOf(needle);
  if (direct !== -1) return 1000 - direct + needle.length * 2;

  let score = 0;
  let from = 0;
  let streak = 0;
  for (const char of needle) {
    const index = haystack.indexOf(char, from);
    if (index === -1) return null;
    streak = index === from ? streak + 1 : 1;
    score += 10 + streak * 5 - index;
    from = index + 1;
  }
  return score;
}

/** Best score across the label, keywords and group name. */
export function commandScore(query: string, item: CommandItem): number | null {
  const scores = [
    fuzzyScore(query, item.label),
    ...(item.keywords ?? []).map((keyword) => fuzzyScore(query, keyword)),
    fuzzyScore(query, item.group),
  ].filter((score): score is number => score !== null);
  return scores.length > 0 ? Math.max(...scores) : null;
}

/**
 * Filters and groups commands, keeping the declaration order of groups and
 * ranking matches inside each group. An empty query keeps every item as-is.
 */
export function groupCommands(items: CommandItem[], query: string): CommandGroup[] {
  const groups = new Map<string, Array<{ item: CommandItem; score: number }>>();
  for (const item of items) {
    const score = commandScore(query, item);
    if (score === null) continue;
    const bucket = groups.get(item.group) ?? [];
    bucket.push({ item, score });
    groups.set(item.group, bucket);
  }
  return Array.from(groups.entries()).map(([name, entries]) => ({
    name,
    items: entries.sort((a, b) => b.score - a.score).map((entry) => entry.item),
  }));
}

/**
 * Adds search results as they came. They go below commands that contain the
 * query and above those that only match letter by letter, so Enter does not run
 * an unrelated command. Items already listed are not repeated.
 */
export function addFound(groups: CommandGroup[], found: CommandItem[] = [], query: string): CommandGroup[] {
  const listed = new Set(groups.flatMap((group) => group.items.map((item) => item.id)));
  const items = found.filter((item) => !listed.has(item.id));
  if (items.length === 0) return groups;
  const needle = query.trim().toLowerCase();
  const contains = (item: CommandItem) =>
    [item.label, item.group, ...(item.keywords ?? [])].some((text) => text.toLowerCase().includes(needle));
  const direct = groups.filter((group) => group.items.some(contains));
  const loose = groups.filter((group) => !group.items.some(contains));
  return [...direct, { name: items[0].group, items }, ...loose];
}
