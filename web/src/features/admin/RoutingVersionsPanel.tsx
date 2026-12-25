import { useEffect, useMemo, useState } from "react";
import { Badge, Button, Input } from "@/components/ui";
import { formatNumber } from "@/lib/format";
import {
  cloneRoutingRules,
  deleteRoutingVersion,
  diffRoutingRules,
  readRoutingVersions,
  restoreRoutingVersion,
  RoutingRule,
  RoutingVersion,
  saveRoutingVersion,
} from "./routingVersions";

export interface RoutingVersionsPanelProps {
  /** Current routing rules as the JSON string the form submits. */
  value: string;
  onChange: (next: string) => void;
  /** Versions are tenant-scoped; pass the session tenant id. */
  tenantId: string;
  /** Scope within the tenant, e.g. the automation key. */
  rulesetKey: string;
}

function parseRules(value: string): RoutingRule[] | null {
  const trimmed = value.trim();
  if (!trimmed) return [];
  try {
    const parsed: unknown = JSON.parse(trimmed);
    return Array.isArray(parsed) ? (parsed as RoutingRule[]) : null;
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
 * Named routing versions with clone, compare-before-restore and atomic
 * restore. The current rules stay in the parent form; this panel only writes
 * to it through `onChange`, so a failed restore leaves the form untouched.
 */
export function RoutingVersionsPanel({ value, onChange, tenantId, rulesetKey }: RoutingVersionsPanelProps) {
  const [versions, setVersions] = useState<RoutingVersion[]>(() =>
    readRoutingVersions(tenantId, rulesetKey),
  );
  const [name, setName] = useState("");
  const [selectedId, setSelectedId] = useState<string | null>(null);
  const [error, setError] = useState<string | null>(null);
  const [notice, setNotice] = useState<string | null>(null);
  const [pendingDelete, setPendingDelete] = useState<string | null>(null);
  const [restoringId, setRestoringId] = useState<string | null>(null);

  // The panel stays mounted while the automation key is typed, so a scope
  // change must reload the history instead of acting on the previous one.
  useEffect(() => {
    setVersions(readRoutingVersions(tenantId, rulesetKey));
    setSelectedId(null);
    setPendingDelete(null);
    setError(null);
    setNotice(null);
  }, [tenantId, rulesetKey]);

  const current = useMemo(() => parseRules(value), [value]);
  const selected = versions.find((version) => version.id === selectedId) ?? null;
  const diff = useMemo(
    () => (selected && current ? diffRoutingRules(current, selected.rules) : []),
    [selected, current],
  );

  const save = () => {
    setError(null);
    setNotice(null);
    if (!current) {
      setError("Fix the routing JSON before saving a version.");
      return;
    }
    const next = saveRoutingVersion({ tenantId, rulesetKey, name, rules: current });
    setVersions(next);
    setName("");
    setNotice(`Saved version "${next[0]?.name}".`);
  };

  const clone = (version: RoutingVersion) => {
    setError(null);
    onChange(JSON.stringify(cloneRoutingRules(version.rules), null, 2));
    setNotice(`Cloned "${version.name}" into the editor. The version history is unchanged.`);
  };

  // Restores are serialized in the panel. The helper also re-checks the
  // history before writing it: if another tab changed it, the restored rules
  // are persisted back (rollback) and the latest history is reported.
  const restore = async (version: RoutingVersion) => {
    if (restoringId) return;
    setError(null);
    setNotice(null);
    if (!current) {
      setError("Fix the routing JSON before restoring a version.");
      return;
    }
    setRestoringId(version.id);
    try {
      const result = await restoreRoutingVersion({
        tenantId,
        rulesetKey,
        versionId: version.id,
        currentRules: current,
        persist: async (rules) => onChange(JSON.stringify(rules, null, 2)),
      });
      if (!result.ok) {
        setVersions(result.versions);
        setError(result.error instanceof Error ? result.error.message : "Restore failed; the rules were rolled back.");
        return;
      }
      setVersions(result.versions);
      setNotice(`Restored "${version.name}".`);
    } finally {
      setRestoringId(null);
    }
  };

  const remove = (version: RoutingVersion) => {
    setVersions(deleteRoutingVersion(tenantId, rulesetKey, version.id));
    if (selectedId === version.id) setSelectedId(null);
  };

  return (
    <div className="space-y-3 rounded border border-slate-800 bg-slate-950/40 p-3">
      <div>
        <p className="text-xs font-semibold uppercase tracking-wide text-slate-400">Rule versions</p>
        <p className="mt-0.5 text-[11px] text-slate-500">
          Named snapshots, capped at 10 per tenant and ruleset. Restoring is atomic.
        </p>
        <div className="mt-2 flex gap-2">
          <Input
            placeholder="version name"
            value={name}
            onChange={(event) => setName(event.target.value)}
            aria-label="Version name"
          />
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
            <li key={version.id} className="flex flex-wrap items-center gap-1.5 rounded border border-slate-800 px-2 py-1 text-xs">
              <span className="min-w-0 flex-1 truncate text-slate-300" title={version.name}>
                {version.name}
              </span>
              <span className="font-mono text-[10px] text-slate-500">{formatNumber(version.rules.length)} rules</span>
              <Button size="sm" variant="ghost" onClick={() => setSelectedId(selectedId === version.id ? null : version.id)}>
                Compare
              </Button>
              <Button size="sm" variant="ghost" onClick={() => clone(version)}>
                Clone
              </Button>
              <Button
                size="sm"
                variant="outline"
                disabled={restoringId !== null}
                onClick={() => void restore(version)}
              >
                {restoringId === version.id ? "Restoring…" : "Restore"}
              </Button>
              {pendingDelete === version.id ? (
                <span className="flex items-center gap-1">
                  <span className="text-[10px] text-red-300">Delete?</span>
                  <Button
                    size="sm"
                    variant="destructive"
                    onClick={() => {
                      remove(version);
                      setPendingDelete(null);
                    }}
                  >
                    Delete
                  </Button>
                  <Button size="sm" variant="ghost" onClick={() => setPendingDelete(null)}>
                    Cancel
                  </Button>
                </span>
              ) : (
                <button
                  type="button"
                  aria-label={`Delete version ${version.name}`}
                  className="text-slate-500 hover:text-red-300"
                  onClick={() => setPendingDelete(version.id)}
                >
                  ×
                </button>
              )}
            </li>
          ))}
        </ul>
      )}

      {selected ? (
        <div>
          <p className="text-xs font-semibold uppercase tracking-wide text-slate-400">
            Compare current → “{selected.name}”
          </p>
          {diff.every((row) => row.kind === "same") ? (
            <p className="mt-1 text-xs text-slate-500">Identical to the current rules.</p>
          ) : (
            <ul className="mt-1 space-y-1">
              {diff
                .filter((row) => row.kind !== "same")
                .map((row) => (
                  <li key={`${row.index}-${row.kind}`} className="flex flex-wrap items-center gap-1.5 text-xs">
                    <span className="font-mono text-[10px] text-slate-500">#{row.index + 1}</span>
                    <Badge variant={row.kind === "added" ? "indigo" : row.kind === "removed" ? "red" : "amber"}>
                      {row.kind}
                    </Badge>
                    {row.kind === "changed" ? (
                      <span className="text-slate-400">{row.fields.join(", ")}</span>
                    ) : null}
                    <span className="min-w-0 flex-1 truncate text-slate-300">
                      {row.kind === "added" ? describeRule(row.after) : describeRule(row.before)}
                      {row.kind === "changed" ? ` → ${describeRule(row.after)}` : ""}
                    </span>
                  </li>
                ))}
            </ul>
          )}
        </div>
      ) : null}

      {error ? <p className="text-xs text-red-300">{error}</p> : null}
      {notice ? <p className="text-xs text-emerald-300">{notice}</p> : null}
      <p className="text-[10px] text-slate-600">
        Scope: tenant {tenantId.slice(0, 8)} · ruleset {rulesetKey}
      </p>
    </div>
  );
}
