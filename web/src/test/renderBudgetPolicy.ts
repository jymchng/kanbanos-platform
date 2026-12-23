/**
 * A render budget is a smoke ceiling, not a benchmark. Regenerating on a
 * faster machine must not tighten (and later flake) a ceiling recorded on
 * slower CI hardware, so an update only ever raises the recorded value.
 */
export function nextRenderBudget(existing: number | undefined, measuredMs: number): number {
  const measured = Number.isFinite(measuredMs) ? Math.max(0, measuredMs) : 0;
  const current = typeof existing === "number" && Number.isFinite(existing) ? existing : 0;
  return Math.max(current, Math.ceil(measured * 3));
}
