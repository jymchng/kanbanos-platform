import { useState } from "react";
import { useQuery } from "@tanstack/react-query";
import { getAnalytics } from "@/lib/api";
import { Skeleton } from "@/components/ui/Skeleton";
import { ScrollRegion } from "@/components/ui/ScrollRegion";
import { formatDay, formatNumber } from "@/lib/format";
import { defaultRange, formatDuration } from "./analyticsHelpers";

function Stat({ label, value, note }: { label: string; value: string; note: string }) {
  return (
    <div className="border border-slate-800 bg-slate-900 px-3 py-2">
      <p className="font-mono text-[10px] uppercase tracking-label text-slate-500">{label}</p>
      <p className="mt-1 font-mono text-lg font-bold leading-none text-slate-100">{value}</p>
      <p className="mt-1 text-[10px] text-slate-500">{note}</p>
    </div>
  );
}

/** Lead/cycle time and cumulative flow for the workspace's tenant. */
export function AnalyticsPanel() {
  const [range, setRange] = useState(() => defaultRange());
  const query = useQuery({
    queryKey: ["analytics", range.from, range.to],
    queryFn: () => getAnalytics(range),
    enabled: range.from !== "" && range.to !== "",
  });
  const report = query.data;

  return (
    <section className="mt-8" aria-labelledby="analytics-heading">
      <div className="flex flex-wrap items-baseline gap-3 border-b border-slate-800 pb-2">
        <h2 id="analytics-heading" className="font-mono text-[11px] font-bold uppercase tracking-label text-slate-400">
          Cycle time &amp; flow
        </h2>
        <span className="h-px flex-1 bg-slate-800" />
        <label className="flex items-center gap-1 font-mono text-[10px] uppercase tracking-wide text-slate-500">
          From
          <input
            type="date"
            value={range.from}
            max={range.to}
            onChange={(event) => setRange((current) => ({ ...current, from: event.target.value }))}
            className="rounded border border-slate-800 bg-slate-950 px-1.5 py-1 text-[11px] text-slate-300 focus:border-indigo-600 focus:outline-none focus:ring-1 focus:ring-indigo-600"
          />
        </label>
        <label className="flex items-center gap-1 font-mono text-[10px] uppercase tracking-wide text-slate-500">
          To
          <input
            type="date"
            value={range.to}
            min={range.from}
            onChange={(event) => setRange((current) => ({ ...current, to: event.target.value }))}
            className="rounded border border-slate-800 bg-slate-950 px-1.5 py-1 text-[11px] text-slate-300 focus:border-indigo-600 focus:outline-none focus:ring-1 focus:ring-indigo-600"
          />
        </label>
      </div>

      {query.isLoading ? (
        <div className="mt-3 grid gap-2 sm:grid-cols-3">
          {Array.from({ length: 3 }).map((_, index) => (
            <Skeleton key={index} className="h-16 w-full" />
          ))}
        </div>
      ) : query.isError ? (
        <p className="mt-3 border border-red-900/60 bg-red-950/20 px-3 py-2 text-xs text-red-300">
          Could not load analytics: {query.error instanceof Error ? query.error.message : "unknown error"}
        </p>
      ) : report ? (
        <>
          <div className="mt-3 grid gap-2 sm:grid-cols-3">
            <Stat label="Completed" value={formatNumber(report.summary.completed)} note="cards finished in range" />
            <Stat
              label="Avg lead"
              value={formatDuration(report.summary.average_lead_seconds)}
              note={`median ${formatDuration(report.summary.median_lead_seconds)} · created to done`}
            />
            <Stat
              label="Avg cycle"
              value={formatDuration(report.summary.average_cycle_seconds)}
              note={`median ${formatDuration(report.summary.median_cycle_seconds)} · started to done`}
            />
          </div>

          <div className="mt-3 grid gap-3 lg:grid-cols-2">
            <div className="min-w-0 border border-slate-800 bg-slate-900">
              <div className="border-b border-slate-800 px-3 py-2 font-mono text-[10px] uppercase tracking-label text-slate-500">
                Per card
              </div>
              {report.cards.length === 0 ? (
                <p className="px-3 py-3 text-xs text-slate-500">No cards completed in this range.</p>
              ) : (
                <ScrollRegion label="Completed cards" className="max-h-64 overflow-y-auto">
                  <table className="w-full text-left text-xs">
                    <thead className="sticky top-0 bg-slate-900 font-mono text-[10px] uppercase tracking-wide text-slate-500">
                      <tr>
                        <th className="px-3 py-1.5">Card</th>
                        <th className="px-3 py-1.5 text-right">Lead</th>
                        <th className="px-3 py-1.5 text-right">Cycle</th>
                      </tr>
                    </thead>
                    <tbody className="divide-y divide-slate-800">
                      {report.cards.map((card) => (
                        <tr key={card.task_id}>
                          <td className="max-w-0 truncate px-3 py-1.5 text-slate-300">
                            <span className="text-slate-500">#{card.number}</span> {card.title}
                          </td>
                          <td className="whitespace-nowrap px-3 py-1.5 text-right font-mono text-[11px] text-slate-400">
                            {formatDuration(card.lead_seconds)}
                          </td>
                          <td className="whitespace-nowrap px-3 py-1.5 text-right font-mono text-[11px] text-slate-400">
                            {formatDuration(card.cycle_seconds)}
                          </td>
                        </tr>
                      ))}
                    </tbody>
                  </table>
                </ScrollRegion>
              )}
            </div>

            <div className="min-w-0 border border-slate-800 bg-slate-900">
              <div className="border-b border-slate-800 px-3 py-2 font-mono text-[10px] uppercase tracking-label text-slate-500">
                Cumulative flow
              </div>
              <p className="border-b border-slate-800 px-3 py-2 text-xs text-slate-400">
                Cards in each state at the end of the day (UTC). A cancelled card counts in its workflow&apos;s cancelled
                state. If the workflow has none, the card leaves the flow.
              </p>
              <ScrollRegion label="Cumulative flow table" className="max-h-64 overflow-auto">
                <table className="w-full text-left text-xs">
                  <thead className="sticky top-0 bg-slate-900 font-mono text-[10px] uppercase tracking-wide text-slate-500">
                    <tr>
                      <th className="px-3 py-1.5">Day</th>
                      {report.states.map((state) => (
                        <th key={state} className="px-2 py-1.5 text-right">
                          {state}
                        </th>
                      ))}
                      <th className="px-3 py-1.5 text-right">Total</th>
                    </tr>
                  </thead>
                  <tbody className="divide-y divide-slate-800">
                    {report.flow.map((point) => (
                      <tr key={point.date}>
                        <td className="whitespace-nowrap px-3 py-1 font-mono text-[11px] text-slate-400">{formatDay(point.date)}</td>
                        {report.states.map((state) => (
                          <td key={state} className="px-2 py-1 text-right font-mono text-[11px] text-slate-400">
                            {formatNumber(point.counts[state] ?? 0)}
                          </td>
                        ))}
                        <td className="px-3 py-1 text-right font-mono text-[11px] text-slate-200">{formatNumber(point.total)}</td>
                      </tr>
                    ))}
                  </tbody>
                </table>
              </ScrollRegion>
            </div>
          </div>
        </>
      ) : null}
    </section>
  );
}
