import type { BoardVelocity, CycleBurndown } from "@/lib/api";
import { formatNumber } from "@/lib/format";

/** Burndown line chart: remaining cards per day, with the ideal straight line. */
export function BurndownChart({ burndown }: { burndown: CycleBurndown }) {
  const points = burndown.points;
  if (points.length === 0) {
    return <p className="text-xs text-slate-500">No burndown yet: the cycle has not started.</p>;
  }
  const width = 360;
  const height = 150;
  const pad = 24;
  const max = Math.max(burndown.committed, 1);
  const x = (index: number) =>
    pad + (points.length === 1 ? 0 : (index * (width - 2 * pad)) / (points.length - 1));
  const y = (value: number) => height - pad - (value / max) * (height - 2 * pad);
  const line = (values: number[]) =>
    values.map((value, index) => `${x(index).toFixed(1)},${y(value).toFixed(1)}`).join(" ");
  const remaining = line(points.map((point) => point.remaining));
  const ideal = line(points.map((point) => point.ideal));
  const last = points[points.length - 1];

  return (
    <figure>
      <svg
        role="img"
        aria-label={`Burndown for the cycle: ${formatNumber(burndown.completed)} of ${formatNumber(burndown.committed)} cards completed, ${formatNumber(last.remaining)} remaining`}
        viewBox={`0 0 ${width} ${height}`}
        className="h-auto w-full max-w-md"
      >
        <title>Cycle burndown</title>
        <line x1={pad} y1={height - pad} x2={width - pad} y2={height - pad} stroke="currentColor" className="text-slate-700" />
        <line x1={pad} y1={pad} x2={pad} y2={height - pad} stroke="currentColor" className="text-slate-700" />
        <polyline
          data-testid="burndown-ideal"
          points={ideal}
          fill="none"
          stroke="currentColor"
          strokeDasharray="4 4"
          className="text-slate-600"
        />
        <polyline
          data-testid="burndown-remaining"
          points={remaining}
          fill="none"
          strokeWidth={2}
          stroke="currentColor"
          className="text-indigo-400"
        />
      </svg>
      <figcaption className="mt-1 text-[11px] text-slate-400">
        {formatNumber(burndown.completed)} of {formatNumber(burndown.committed)} completed · {formatNumber(last.remaining)} remaining
        <span className="ml-2 text-slate-500">solid = remaining, dashed = ideal</span>
      </figcaption>
    </figure>
  );
}

/** Velocity bars: completed cards per cycle, scaled to the busiest cycle. */
export function VelocityChart({ velocity }: { velocity: BoardVelocity }) {
  const max = Math.max(1, ...velocity.cycles.map((entry) => Math.max(entry.committed, entry.velocity)));
  return (
    <figure>
      <div className="flex items-center gap-2 text-[11px] text-slate-400">
        Average velocity
        <span
          data-testid="velocity-average"
          className="rounded-full border border-indigo-800 bg-indigo-950/60 px-2 py-0.5 font-mono text-indigo-200"
        >
          {formatNumber(velocity.average)}
        </span>
      </div>
      {velocity.cycles.length === 0 ? (
        <p className="mt-2 text-xs text-slate-500">No cycles yet.</p>
      ) : (
        <ul aria-label="Velocity per cycle" className="mt-2 space-y-1.5">
          {velocity.cycles.map((entry) => (
            <li key={entry.cycle_id}>
              <div className="flex items-baseline justify-between gap-2 text-[11px]">
                <span className="truncate text-slate-300">{entry.name}</span>
                <span className="shrink-0 font-mono text-slate-500">
                  {formatNumber(entry.completed)}/{formatNumber(entry.committed)}
                </span>
              </div>
              <div
                className="mt-0.5 h-1.5 overflow-hidden rounded bg-slate-800"
                role="img"
                aria-label={`${entry.name}: ${formatNumber(entry.completed)} of ${formatNumber(entry.committed)} cards completed`}
              >
                <div
                  className="h-full rounded bg-indigo-400"
                  style={{ width: `${(entry.velocity / max) * 100}%` }}
                />
              </div>
            </li>
          ))}
        </ul>
      )}
    </figure>
  );
}
