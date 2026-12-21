// Dev-only render counters used by the board performance benchmarks.
// Production builds guard every call with `import.meta.env.DEV`, so the whole
// mechanism is dead-code-eliminated outside development and tests.

const cardRenders = new Map<string, number>();

export function recordCardRender(cardId: string): void {
  cardRenders.set(cardId, (cardRenders.get(cardId) ?? 0) + 1);
}

export function cardRenderCount(cardId: string): number {
  return cardRenders.get(cardId) ?? 0;
}

export function totalCardRenders(): number {
  let total = 0;
  for (const count of cardRenders.values()) total += count;
  return total;
}

export function resetCardRenderCounts(): void {
  cardRenders.clear();
}

const commentRenders = new Map<string, number>();

export function recordCommentRender(commentId: string): void {
  commentRenders.set(commentId, (commentRenders.get(commentId) ?? 0) + 1);
}

export function totalCommentRenders(): number {
  let total = 0;
  for (const count of commentRenders.values()) total += count;
  return total;
}

export function resetCommentRenderCounts(): void {
  commentRenders.clear();
}
