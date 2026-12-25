import { useEffect, useMemo, useState } from "react";
import { Badge, Button, Input } from "@/components/ui";
import { formatNumber } from "@/lib/format";
import {
  deleteRoutingVersion,
  diffFromPinnedBaseline,
  readRoutingVersions,
  normalizeRoutingRules,
  RoutingRule,
  RoutingVersion,
  saveRoutingVersion,
  setRoutingVersionPinned,
  updateRoutingVersionMeta,
} from "./routingVersionPins";

export interface RoutingPinsPanelProps {
  /** Current routing rules as the JSON string the form submits. */
  value: string;
  tenantId: string;
  rulesetKey: string;
}

function parseRules(value: string): RoutingRule[] | null {
  const trimmed = value.trim();
  if (!trimmed) return [];
  try {
    return normalizeRoutingRules(JSON.parse(trimmed) as unknown);
  } catch {
    return null;
  }
}

function describeRule(rule: RoutingRule | undefined): string {
  if (!rule) return "no rule";
  const parts: string[] = [];
  if (rule.priorities?.length) parts.push(`priority ${rule.priorities.join("/")}`);
  if (rule.type_keys?.length) parts.push(`type ${rule.type_keys.join("/")}`);
  if (rule.assignee_ids?.length) parts.push(`assignee ${rule.assignee_ids.join("/")}`);
  if (rule.board_id) parts.push(`board ${rule.board_id}`);
  const criteria = parts.length > 0 ? parts.join(" · ") : "catch-all";
  return `${criteria} → ${(rule.recipients ?? []).join(", ") || "no recipients"}`;
}

/**
 * Pinned routing versions with labels/notes and a diff against the pinned
 * baseline. Pinned entries survive the cap, so this panel is also where the
 * user manages which snapshots are protected.
 */
export function RoutingPinsPanel({ value, tenantId, rulesetKey }: RoutingPinsPanelProps) {
  const [versions, setVersions] = useState<RoutingVersion[]>(() =>
    readRoutingVersions(tenantId, rulesetKey),
  );
  const [name, setName] = useState("");
  const [labels, setLabels] = useState("");
  const [note, setNote] = useState("");
  const [editingId, setEditingId] = useState<string | null>(null);
  const [editLabels, setEditLabels] = useState("");
  const [editNote, setEditNote] = useState("");
  const [baselineId, setBaselineId] = useState<string | undefined>(undefined);
  const [error, setError] = useState<string | null>(null);
  const [notice, setNotice] = useState<string | null>(null);

  // The ruleset key follows the automation key field, so reload whenever the
  // panel is pointed at another tenant or ruleset.
  useEffect(() => {
    setVersions(readRoutingVersions(tenantId, rulesetKey));
    setEditingId(null);
    setBaselineId(undefined);
    setError(null);
    setNotice(null);
  }, [tenantId, rulesetKey]);

  const current = useMemo(() => parseRules(value), [value]);
  const baselineDiff = useMemo(
    () => (current ? diffFromPinnedBaseline(versions, current, baselineId) : null),
    [versions, current, baselineId],
  );
  const pinnedCount = versions.filter((version) => version.pinned).length;

  const save = () => {
    setError(null);
    setNotice(null);
    if (!current) {
      setError("Fix the routing JSON before saving a version.");
      return;
    }
    setVersions(saveRoutingVersion({ tenantId, rulesetKey, name, rules: current, labels: labels.split(","), note }));
    setName("");
    setLabels("");
    setNote("");
    setNotice("Saved version.");
  };

  const pin = (version: RoutingVersion) => {
    setVersions(setRoutingVersionPinned(tenantId, rulesetKey, version.id, !version.pinned));
    setNotice(version.pinned ? `Unpinned "${version.name}".` : `Pinned "${version.name}". Pinned versions never evict.`);
  };

  const startEdit = (version: RoutingVersion) => {
    setEditingId(version.id);
    setEditLabels((version.labels ?? []).join(", "));
    setEditNote(version.note ?? "");
  };

  const saveEdit = (version: RoutingVersion) => {
    setVersions(
      updateRoutingVersionMeta(tenantId, rulesetKey, version.id, {
        labels: editLabels.split(","),
        note: editNote,
      }),
    );
    setEditingId(null);
    setNotice("Labels updated.");
  };

  const remove = (version: RoutingVersion) => {
    setVersions(deleteRoutingVersion(tenantId, rulesetKey, version.id));
    if (baselineId === version.id) setBaselineId(undefined);
  };

  return (
    <div className="space-y-3 rounded border border-slate-800 bg-slate-950/40 p-3">
      <div>
        <p className="text-xs font-semibold uppercase tracking-wide text-slate-400">Versions, pins and labels</p>
        <p className="mt-0.5 text-[11px] text-slate-500">
          {formatNumber(versions.length)} saved · {formatNumber(pinnedCount)} pinned. Pinned versions never evict.
        </p>
        <div className="mt-2 grid gap-2 sm:grid-cols-3">
          <Input placeholder="version name" value={name} onChange={(e) => setName(e.target.value)} aria-label="Version name" />
          <Input placeholder="labels, comma separated" value={labels} onChange={(e) => setLabels(e.target.value)} aria-label="Version labels" />
          <Input placeholder="note" value={note} onChange={(e) => setNote(e.target.value)} aria-label="Version note" />
        </div>
        <div className="mt-1 flex justify-end">
          <Button size="sm" variant="secondary" disabled={!current} onClick={save}>
            Save version
          </Button>
        </div>
      </div>

      {versions.length === 0 ? (
        <p className="text-xs text-slate-500">No saved versions yet.</p>
      ) : (
        <ul className="space-y-1">
          {versions.map((version) => (
            <li key={version.id} className="rounded border border-slate-800 px-2 py-1 text-xs">
              <div className="flex flex-wrap items-center gap-1.5">
                <span className="min-w-0 flex-1 truncate text-slate-300" title={version.name}>
                  {version.name}
                </span>
                {version.pinned ? <Badge variant="amber">pinned</Badge> : null}
                {(version.labels ?? []).map((label) => (
                  <Badge key={label} variant="slate">
                    {label}
                  </Badge>
                ))}
                <span className="font-mono text-[10px] text-slate-500">{formatNumber(version.rules.length)} rules</span>
                <Button size="sm" variant="ghost" onClick={() => pin(version)}>
                  {version.pinned ? "Unpin" : "Pin"}
                </Button>
                <Button size="sm" variant="ghost" onClick={() => startEdit(version)}>
                  Labels
                </Button>
                {version.pinned ? (
                  <Button size="sm" variant="ghost" onClick={() => setBaselineId(version.id)}>
                    Baseline
                  </Button>
                ) : null}
                <button
                  type="button"
                  aria-label={`Delete version ${version.name}`}
                  className="text-slate-500 hover:text-red-300"
                  onClick={() => remove(version)}
                >
                  ×
                </button>
              </div>
              {version.note ? <p className="mt-0.5 text-[11px] text-slate-500">{version.note}</p> : null}
              {editingId === version.id ? (
                <div className="mt-1 flex flex-wrap gap-1.5">
                  <Input
                    className="min-w-0 flex-1"
                    aria-label={`Labels for ${version.name}`}
                    value={editLabels}
                    onChange={(e) => setEditLabels(e.target.value)}
                  />
                  <Input
                    className="min-w-0 flex-1"
                    aria-label={`Note for ${version.name}`}
                    value={editNote}
                    onChange={(e) => setEditNote(e.target.value)}
                  />
                  <Button size="sm" variant="outline" onClick={() => saveEdit(version)}>
                    Save
                  </Button>
                </div>
              ) : null}
            </li>
          ))}
        </ul>
      )}

      <div>
        <p className="text-xs font-semibold uppercase tracking-wide text-slate-400">
          Compare current → pinned baseline
        </p>
        {!baselineDiff ? (
          <p className="mt-1 text-xs text-slate-500">Pin a version to use it as the baseline.</p>
        ) : (
          <>
            <p className="mt-1 text-[11px] text-slate-500">Baseline: {baselineDiff.baseline.name}</p>
            {baselineDiff.rows.every((row) => row.kind === "same") ? (
              <p className="mt-1 text-xs text-slate-500">Current rules match the baseline.</p>
            ) : (
              <ul className="mt-1 space-y-1">
                {baselineDiff.rows
                  .filter((row) => row.kind !== "same")
                  .map((row) => (
                    <li key={`${row.index}-${row.kind}`} className="flex flex-wrap items-center gap-1.5 text-xs">
                      <span className="font-mono text-[10px] text-slate-500">#{row.index + 1}</span>
                      <Badge variant={row.kind === "added" ? "indigo" : row.kind === "removed" ? "red" : "amber"}>
                        {row.kind}
                      </Badge>
                      {row.kind === "changed" ? <span className="text-slate-400">{row.fields.join(", ")}</span> : null}
                      <span className="min-w-0 flex-1 truncate text-slate-300">
                        {row.kind === "added" ? describeRule(row.after) : describeRule(row.before)}
                        {row.kind === "changed" ? ` → ${describeRule(row.after)}` : ""}
                      </span>
                    </li>
                  ))}
              </ul>
            )}
          </>
        )}
      </div>

      {error ? <p className="text-xs text-red-300">{error}</p> : null}
      {notice ? <p className="text-xs text-emerald-300">{notice}</p> : null}
      <p className="text-[10px] text-slate-600">
        Scope: tenant {tenantId.slice(0, 8)} · ruleset {rulesetKey}
      </p>
    </div>
  );
}
