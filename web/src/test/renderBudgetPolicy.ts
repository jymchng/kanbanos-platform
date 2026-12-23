/**
 * A render budget is a smoke ceiling, not a benchmark. Regenerating on a
 * faster machine must not tighten (and later flake) a ceiling recorded on
 * slower CI hardware, so an update only ever raises the recorded value.
 */
export function nextRenderBudget(existing: number | undefined, measuredMs: number): number {
  return Math.max(existing ?? 0, Math.ceil(measuredMs * 3));
}
