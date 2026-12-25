import { useEffect, useState } from "react";
import { Badge, Button, Select, Textarea } from "@/components/ui";
import { formatNumber } from "@/lib/format";
import {
  applyRoutingImport,
  exportRoutingVersions,
  ImportMode,
  parseRoutingVersionExport,
  planRoutingImport,
  RoutingImportPlan,
  RoutingVersionExport,
  serializeRoutingVersionExport,
} from "./routingVersionTransfer";

export interface RoutingTransferPanelProps {
  tenantId: string;
  rulesetKey: string;
}

const MODE_HELP: Record<ImportMode, string> = {
  rename: "Keep existing versions; colliding imports get a suffix.",
  merge: "Fold imports into versions with the same name (labels union, pins stick).",
  replace: "Drop the existing versions for this tenant/ruleset.",
};

/**
 * Export/import for routing versions. Import always targets the current
 * tenant/ruleset; the file's source ids are ignored. Preview is a dry run.
 */
export function RoutingTransferPanel({ tenantId, rulesetKey }: RoutingTransferPanelProps) {
  const [exportText, setExportText] = useState("");
  const [importText, setImportText] = useState("");
  const [mode, setMode] = useState<ImportMode>("rename");
  const [parsed, setParsed] = useState<RoutingVersionExport | null>(null);
  const [plan, setPlan] = useState<RoutingImportPlan | null>(null);
  const [error, setError] = useState<string | null>(null);
  const [notice, setNotice] = useState<string | null>(null);

  useEffect(() => {
    if (!parsed) return;
    setPlan(planRoutingImport(parsed, { tenantId, rulesetKey, mode }));
  }, [parsed, mode, tenantId, rulesetKey]);

  const doExport = () => {
    setError(null);
    setExportText(serializeRoutingVersionExport(exportRoutingVersions(tenantId, rulesetKey)));
    setNotice("Exported the current versions.");
  };

  const preview = () => {
    setError(null);
    setNotice(null);
    try {
      const data = parseRoutingVersionExport(importText);
      setParsed(data);
      setPlan(planRoutingImport(data, { tenantId, rulesetKey, mode }));
      setNotice(`Dry run: ${formatNumber(data.versions.length)} version(s) in the file. Nothing was written.`);
    } catch (e) {
      setParsed(null);
      setPlan(null);
      setError(e instanceof Error ? e.message : "Could not parse the export.");
    }
  };

  const commit = () => {
    if (!parsed) return;
    setError(null);
    const result = applyRoutingImport(parsed, { tenantId, rulesetKey, mode });
    setPlan(result.plan);
    if (!result.ok) {
      setError(result.error instanceof Error ? result.error.message : "Import failed and was rolled back.");
      return;
    }
    setNotice(`Imported with mode "${mode}".`);
  };

  return (
    <div className="space-y-3 rounded border border-slate-800 bg-slate-950/40 p-3">
      <div>
        <p className="text-xs font-semibold uppercase tracking-wide text-slate-400">Export / import versions</p>
        <p className="mt-0.5 text-[11px] text-slate-500">
          Tenant/ruleset ids are remapped to the current scope on import; source ids are never reused.
        </p>
        <div className="mt-2 flex justify-end">
          <Button size="sm" variant="secondary" onClick={doExport}>
            Export versions
          </Button>
        </div>
        {exportText ? (
          <Textarea rows={3} readOnly className="mt-1 font-mono" value={exportText} aria-label="Exported routing versions" />
        ) : null}
      </div>

      <div>
        <div className="flex flex-wrap items-center gap-2">
          <Select
            className="w-40"
            aria-label="Import conflict mode"
            value={mode}
            onChange={(event) => setMode(event.target.value as ImportMode)}
          >
            <option value="rename">Rename conflicts</option>
            <option value="merge">Merge by name</option>
            <option value="replace">Replace all</option>
          </Select>
          <span className="text-[11px] text-slate-500">{MODE_HELP[mode]}</span>
        </div>
        <Textarea
          rows={3}
          className="mt-1 font-mono"
          placeholder='{"format":"kanbanos.routing-versions",...}'
          value={importText}
          onChange={(event) => {
            setImportText(event.target.value);
            setParsed(null);
            setPlan(null);
            setError(null);
            setNotice(null);
          }}
          aria-label="Routing versions to import"
        />
        <div className="mt-1 flex justify-end gap-1.5">
          <Button size="sm" variant="outline" disabled={!importText.trim()} onClick={preview}>
            Dry-run preview
          </Button>
          <Button size="sm" variant="primary" disabled={!parsed} onClick={commit}>
            Import
          </Button>
        </div>
      </div>

      {plan ? (
        <div className="space-y-1 text-xs">
          <p className="text-slate-400">
            Result: {formatNumber(plan.versions.length)} version(s) · {formatNumber(plan.added.length)} added · {formatNumber(plan.merged.length)} merged ·{" "}
            {formatNumber(plan.renamed.length)} renamed
          </p>
          {plan.renamed.map((entry) => (
            <p key={`${entry.from}-${entry.to}`} className="text-slate-500">
              rename {entry.from} → {entry.to}
            </p>
          ))}
          {plan.replaced.length > 0 ? (
            <p className="text-amber-300">replaced/dropped: {plan.replaced.join(", ")}</p>
          ) : null}
          {plan.evicted.length > 0 ? <p className="text-amber-300">cap drops: {plan.evicted.join(", ")}</p> : null}
          <div className="flex flex-wrap gap-1">
            {plan.conflicts.map((conflict, index) => (
              <Badge key={index} variant={conflict.kind === "destructive" ? "red" : "amber"} title={conflict.message}>
                {conflict.kind}: {conflict.name}
              </Badge>
            ))}
          </div>
        </div>
      ) : null}

      {error ? <p className="text-xs text-red-300">{error}</p> : null}
      {notice ? <p className="text-xs text-emerald-300">{notice}</p> : null}
      <p className="text-[10px] text-slate-600">
        Target: tenant {tenantId.slice(0, 8)} · ruleset {rulesetKey}
      </p>
    </div>
  );
}
