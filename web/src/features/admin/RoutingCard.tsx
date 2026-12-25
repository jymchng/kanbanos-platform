import { useCallback, useEffect, useMemo, useState } from "react";
import { AutomationRoutingAudit, exportRoutingAudit, listRoutingAudit } from "@/lib/api";
import { Badge, Button, Card, Input, Spinner } from "@/components/ui";
import { formatDateTime, formatNumber } from "@/lib/format";
import { parseRouting, reorderRouting, routeLabel, routingDiff } from "./routingAudit";

export interface RoutingCardProps {
  automationId: string;
  name: string;
  /** Whether to offer Save and the audit; the server refuses both without it. */
  canConfigure: boolean;
  initialRouting: string;
  initialFallback: string;
  /** Saves through the page's buildBody so every policy field is preserved. */
  onSave: (routing: string, fallback: string) => Promise<void>;
}

function pretty(text: string): string {
  try {
    return JSON.stringify(JSON.parse(text), null, 2);
  } catch {
    return text;
  }
}

const PAGE_SIZE = 10;

/** Routing/fallback editor (JSON or drag order) plus its filtered audit log. */
export function RoutingCard({
  automationId,
  name,
  canConfigure,
  initialRouting,
  initialFallback,
  onSave,
}: RoutingCardProps) {
  const [routingText, setRoutingText] = useState(() => pretty(initialRouting || "[]"));
  const [fallbackText, setFallbackText] = useState(initialFallback);
  const [dragIndex, setDragIndex] = useState<number | null>(null);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [notice, setNotice] = useState<string | null>(null);

  const [audit, setAudit] = useState<AutomationRoutingAudit[]>([]);
  const [total, setTotal] = useState(0);
  const [page, setPage] = useState(0);
  const [actor, setActor] = useState("");
  const [from, setFrom] = useState("");
  const [to, setTo] = useState("");
  const [loading, setLoading] = useState(true);

  const routes = useMemo(() => parseRouting(routingText), [routingText]);
  const routesValid = useMemo(() => {
    try {
      return Array.isArray(JSON.parse(routingText));
    } catch {
      return false;
    }
  }, [routingText]);

  const loadAudit = useCallback(async () => {
    setLoading(true);
    setError(null);
    try {
      const result = await listRoutingAudit(automationId, {
        actor: actor.trim() || undefined,
        from: from || undefined,
        to: to || undefined,
        limit: PAGE_SIZE,
        offset: page * PAGE_SIZE,
      });
      setAudit(result.items);
      setTotal(result.total);
    } catch (e) {
      setError(e instanceof Error ? e.message : "Could not load the routing audit");
    } finally {
      setLoading(false);
    }
  }, [automationId, actor, from, to, page]);

  useEffect(() => {
    if (canConfigure) void loadAudit();
  }, [canConfigure, loadAudit]);

  const exportAudit = async (format: "csv" | "json") => {
    setError(null);
    try {
      const blob = await exportRoutingAudit(automationId, {
        actor: actor.trim() || undefined,
        from: from || undefined,
        to: to || undefined,
        format,
      });
      const url = URL.createObjectURL(blob);
      const link = document.createElement("a");
      link.href = url;
      link.download = `routing-audit-${automationId}.${format}`;
      document.body.appendChild(link);
      link.click();
      link.remove();
      URL.revokeObjectURL(url);
    } catch (e) {
      setError(e instanceof Error ? e.message : "Could not export the routing audit");
    }
  };

  const save = async () => {
    if (busy) return;
    setBusy(true);
    setError(null);
    setNotice(null);
    try {
      await onSave(routingText.trim() || "[]", fallbackText);
      setNotice("Routing saved. Unchanged values create no audit entry.");
      await loadAudit();
    } catch (e) {
      setError(e instanceof Error ? e.message : "Could not save routing");
    } finally {
      setBusy(false);
    }
  };

  return (
    <Card className="p-4">
      <div className="mb-2 flex flex-wrap items-center gap-2">
        <h2 className="text-sm font-semibold text-slate-100">Routing: {name}</h2>
        <Badge>{formatNumber(routes.length)} rule(s)</Badge>
        {canConfigure ? (
          <Button size="sm" variant="ghost" className="ml-auto" onClick={() => void loadAudit()}>
            Refresh audit
          </Button>
        ) : null}
      </div>

      {error ? <p className="mb-2 rounded border border-red-900 bg-red-950/30 px-2 py-1 text-xs text-red-300">{error}</p> : null}
      {notice ? <p className="mb-2 rounded border border-emerald-900 bg-emerald-950/20 px-2 py-1 text-xs text-emerald-300">{notice}</p> : null}

      <div className="grid grid-cols-1 gap-3 lg:grid-cols-2">
        <div className="space-y-2">
          <label className="block text-[10px] uppercase tracking-label text-slate-500">
            Fallback recipients (comma-separated ids)
            <Input className="mt-1" readOnly={!canConfigure} value={fallbackText} onChange={(e) => setFallbackText(e.target.value)} />
          </label>
          <label className="block text-[10px] uppercase tracking-label text-slate-500">
            Alert routing rules (JSON array)
            <textarea
              rows={6}
              className="mt-1 w-full rounded border border-slate-700 bg-slate-950 px-2 py-1.5 font-mono text-xs text-slate-200 focus:outline-none focus-visible:ring-2 focus-visible:ring-indigo-600"
              readOnly={!canConfigure}
              value={routingText}
              onChange={(e) => setRoutingText(e.target.value)}
            />
          </label>
          <div className="flex flex-wrap items-center gap-2">
            {canConfigure ? (
              <Button size="sm" onClick={() => void save()} disabled={busy || !routesValid}>
                {busy ? "Saving…" : "Save routing"}
              </Button>
            ) : null}
            <Button size="sm" variant="ghost" onClick={() => setRoutingText((text) => pretty(text))}>
              Prettify
            </Button>
            {!routesValid ? <span className="text-[11px] text-amber-300">JSON must be an array to save.</span> : null}
          </div>
        </div>

        <div>
          <p className="text-[10px] uppercase tracking-label text-slate-500">{canConfigure ? "Drag to reorder" : "Rules in order"}</p>
          {routes.length === 0 ? (
            <p className="mt-2 text-xs text-slate-500">No routing rules yet.</p>
          ) : (
            <ul aria-label="Routing rules in order" className="mt-1 space-y-1">
              {routes.map((route, index) => (
                <li
                  key={index}
                  draggable={canConfigure}
                  onDragStart={() => setDragIndex(index)}
                  onDragOver={(event) => event.preventDefault()}
                  onDrop={() => {
                    if (dragIndex !== null) setRoutingText((text) => reorderRouting(text, dragIndex, index));
                    setDragIndex(null);
                  }}
                  onDragEnd={() => setDragIndex(null)}
                  className={
                    (canConfigure ? "cursor-grab " : "") + "rounded border border-slate-800 bg-slate-900/60 px-2 py-1 text-xs text-slate-300 " +
                    (dragIndex === index ? "opacity-50" : "")
                  }
                >
                  <span aria-hidden="true" className="mr-1 text-slate-600">⋮⋮</span>
                  {routeLabel(route, index)}
                </li>
              ))}
            </ul>
          )}
        </div>
      </div>

      {canConfigure ? (
        <div className="mt-4 border-t border-slate-800 pt-3">
          <div className="flex flex-wrap items-end gap-2">
            <h3 className="text-xs font-semibold uppercase tracking-wide text-slate-400">Routing audit</h3>
            <label className="ml-auto flex flex-col gap-0.5 text-[10px] uppercase tracking-label text-slate-500">
              Actor
              <Input
                aria-label="Filter audit by actor"
                className="w-36"
                value={actor}
                onChange={(e) => {
                  setPage(0);
                  setActor(e.target.value);
                }}
              />
            </label>
            <label className="flex flex-col gap-0.5 text-[10px] uppercase tracking-label text-slate-500">
              From
              <Input
                aria-label="Audit from"
                type="date"
                className="w-32"
                value={from}
                onChange={(e) => {
                  setPage(0);
                  setFrom(e.target.value);
                }}
              />
            </label>
            <label className="flex flex-col gap-0.5 text-[10px] uppercase tracking-label text-slate-500">
              To
              <Input
                aria-label="Audit to"
                type="date"
                className="w-32"
                value={to}
                onChange={(e) => {
                  setPage(0);
                  setTo(e.target.value);
                }}
              />
            </label>
            <Button size="sm" variant="outline" onClick={() => void exportAudit("csv")}>
              Export CSV
            </Button>
            <Button size="sm" variant="outline" onClick={() => void exportAudit("json")}>
              Export JSON
            </Button>
          </div>

          {loading ? (
            <div className="mt-2 flex items-center gap-2 text-sm text-slate-400"><Spinner label="" /> Loading audit…</div>
          ) : audit.length === 0 ? (
            <p className="mt-2 text-xs text-slate-500">No routing changes recorded for these filters.</p>
          ) : (
            <ul aria-label="Routing audit entries" className="mt-2 space-y-2">
              {audit.map((entry) => (
                <li key={entry.id} className="rounded border border-slate-800 bg-slate-900/50 p-2">
                  <div className="flex flex-wrap items-center gap-2 text-[10px] text-slate-500">
                    <span className="font-mono uppercase tracking-wide">{entry.actor_type || "actor"} {entry.actor_id}</span>
                    <time className="ml-auto" dateTime={entry.changed_at}>{formatDateTime(entry.changed_at)}</time>
                  </div>
                  <div className="mt-1 space-y-0.5">
                    {routingDiff(entry.before, entry.after).map((row) => (
                      <div key={row.field} className="text-[11px]">
                        <span className="text-slate-400">{row.label}: </span>
                        <code className="break-all text-red-300">{row.before}</code>
                        <span className="mx-1 text-slate-500">→</span>
                        <code className="break-all text-emerald-300">{row.after}</code>
                      </div>
                    ))}
                  </div>
                </li>
              ))}
            </ul>
          )}

          <div className="mt-2 flex items-center justify-end gap-2 text-[10px] text-slate-500">
            <span>{formatNumber(total)} entries · page {formatNumber(page + 1)}</span>
            <Button size="sm" variant="ghost" disabled={page === 0} onClick={() => setPage((p) => p - 1)}>
              Previous
            </Button>
            <Button
              size="sm"
              variant="ghost"
              disabled={(page + 1) * PAGE_SIZE >= total}
              onClick={() => setPage((p) => p + 1)}
            >
              Next
            </Button>
          </div>
        </div>
      ) : null}
    </Card>
  );
}
