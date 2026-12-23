/**
 * Stable budget key for a Vite manifest entry.
 *
 * Shared chunk names carry a content hash (`_BoardPage-Lx5CTLai.js`) that
 * changes on every unrelated edit, which made `performance-budget.json`
 * conflict in nearly every web PR. Key the budget on the chunk base name
 * instead; the measured size is what the budget actually guards.
 */
export function budgetKeyFor(source) {
  return source.replace(/-[A-Za-z0-9_-]{8}(?=\.js$)/, "");
}
