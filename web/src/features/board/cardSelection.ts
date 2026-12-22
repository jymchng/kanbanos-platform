// Selection helpers for the board's multi-select mode. Selection lives in the
// page as a set of card ids, not in the rows, so a card keeps its selected
// state when virtualization unmounts and remounts it.

/** Toggles one card in or out of the selection. */
export function toggleSelection(selected: Set<string>, id: string): Set<string> {
  const next = new Set(selected);
  if (next.has(id)) next.delete(id);
  else next.add(id);
  return next;
}

/**
 * Adds the inclusive range between the anchor and the target in board order.
 * Without a usable anchor it behaves like a single toggle-on.
 */
export function selectRange(
  orderedIds: string[],
  selected: Set<string>,
  anchor: string | null,
  target: string,
): Set<string> {
  const next = new Set(selected);
  const to = orderedIds.indexOf(target);
  if (to === -1) return next;
  const from = anchor ? orderedIds.indexOf(anchor) : -1;
  if (from === -1) {
    next.add(target);
    return next;
  }
  const [low, high] = from <= to ? [from, to] : [to, from];
  for (let index = low; index <= high; index += 1) next.add(orderedIds[index]);
  return next;
}

/** Selects every id, or clears them all when they are already selected. */
export function toggleAllSelection(selected: Set<string>, ids: string[]): Set<string> {
  const next = new Set(selected);
  const all = ids.length > 0 && ids.every((id) => next.has(id));
  for (const id of ids) {
    if (all) next.delete(id);
    else next.add(id);
  }
  return next;
}
