/**
 * FeatureFlagsPage — tenant-scoped feature-flag administration. Each row is a
 * flag from the platform catalogue (or a tenant-only key) with a mode
 * (default/off/on/rollout), a rollout percentage and its resolved value for
 * this tenant. Saving invalidates the shared flags query so FeatureGate
 * consumers update without a reload.
 */
import { useEffect, useState } from "react";
import { useQueryClient } from "@tanstack/react-query";
import { deleteFeatureFlag, setFeatureFlag } from "@/lib/api";
import type { FeatureFlag } from "@/lib/api";
import { featureFlagsKey, useFeatureFlags } from "@/lib/featureFlags";
import { AsyncButton, Badge, Button, Card, Input, Select, Spinner } from "@/components/ui";
import { NeedsPermission, useMayAdminister } from "./tenantPermission";

function FlagRow({ flag, mayEdit }: { flag: FeatureFlag; mayEdit: boolean }) {
  const queryClient = useQueryClient();
  const [mode, setMode] = useState(flag.mode);
  const [percentage, setPercentage] = useState(String(flag.percentage));
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);

  useEffect(() => {
    setMode(flag.mode);
    setPercentage(String(flag.percentage));
  }, [flag.mode, flag.percentage]);

  const invalidate = () => queryClient.invalidateQueries({ queryKey: featureFlagsKey });

  const save = async () => {
    setBusy(true);
    setError(null);
    try {
      await setFeatureFlag(flag.key, { mode, percentage: Number(percentage) || 0, description: flag.description });
      await invalidate();
    } catch (e) {
      setError(e instanceof Error ? e.message : String(e));
    } finally {
      setBusy(false);
    }
  };

  const reset = async () => {
    setBusy(true);
    setError(null);
    try {
      await deleteFeatureFlag(flag.key);
      await invalidate();
    } catch (e) {
      setError(e instanceof Error ? e.message : String(e));
    } finally {
      setBusy(false);
    }
  };

  return (
    <tr className="border-b border-slate-800 align-top">
      <td className="py-2 pr-3">
        <div className="font-mono text-xs text-slate-200">{flag.key}</div>
        <div className="text-[11px] text-slate-500">{flag.description || "No description"}</div>
        {error ? <div className="text-[11px] text-red-300">{error}</div> : null}
      </td>
      <td className="py-2 pr-3">
        <Badge className={flag.enabled ? "border-emerald-700 text-emerald-300" : "border-slate-700 text-slate-400"}>
          {flag.enabled ? "enabled" : "disabled"}
        </Badge>
        <div className="mt-1 text-[10px] text-slate-600">
          default: {flag.default ? "on" : "off"} · {flag.configured ? "tenant override" : "catalogue"}
        </div>
      </td>
      <td className="py-2 pr-3">
        <Select disabled={!mayEdit} aria-label={`Mode for ${flag.key}`} value={mode} onChange={(event) => setMode(event.target.value)}>
          <option value="default">default</option>
          <option value="off">off</option>
          <option value="on">on</option>
          <option value="rollout">rollout</option>
        </Select>
      </td>
      <td className="py-2 pr-3">
        <Input
          aria-label={`Rollout percentage for ${flag.key}`}
          type="number"
          min={0}
          max={100}
          disabled={!mayEdit || mode !== "rollout"}
          className="w-24"
          value={percentage}
          onChange={(event) => setPercentage(event.target.value)}
        />
      </td>
      {mayEdit ? (
        <td className="py-2">
          <div className="flex gap-1">
            <AsyncButton
              size="sm"
              variant="secondary"
              loading={busy}
              loadingLabel="Saving…"
              onClick={() => void save()}
            >
              Save
            </AsyncButton>
            <Button
              size="sm"
              variant="ghost"
              disabled={busy || !flag.configured}
              onClick={() => void reset()}
            >
              Reset
            </Button>
          </div>
        </td>
      ) : null}
    </tr>
  );
}

export default function FeatureFlagsPage() {
  const query = useFeatureFlags();
  const mayEdit = useMayAdminister("configure", "feature_flag");
  const flags = query.data?.items ?? [];

  return (
    <div className="space-y-3 p-4">
      <div>
        <h1 className="text-sm font-bold uppercase tracking-[0.12em] text-slate-200">Feature flags</h1>
        <p className="text-xs text-slate-500">
          Tenant-wide switches. Rollout uses a deterministic tenant bucket, so the same tenant always
          gets the same decision for a flag.
        </p>
      </div>
      {mayEdit ? null : <NeedsPermission action="Changing a flag" permission="configure" />}
      {query.isError ? (
        <div className="rounded border border-red-800 bg-red-950/60 px-3 py-2 text-sm text-red-200">
          {query.error instanceof Error ? query.error.message : "Could not load flags"}
        </div>
      ) : null}
      <Card className="p-3">
        {query.isLoading ? (
          <div className="flex items-center gap-2 p-2 text-sm text-slate-400"><Spinner label="" /> Loading flags...</div>
        ) : (
          <table className="w-full text-sm">
            <thead>
              <tr className="border-b border-slate-800 text-left text-xs uppercase tracking-wide text-slate-500">
                <th className="py-1 pr-3 font-medium">Flag</th>
                <th className="py-1 pr-3 font-medium">Resolved</th>
                <th className="py-1 pr-3 font-medium">Mode</th>
                <th className="py-1 pr-3 font-medium">Rollout %</th>
                {mayEdit ? <th className="py-1 font-medium">Actions</th> : null}
              </tr>
            </thead>
            <tbody>
              {flags.map((flag) => <FlagRow key={flag.key} flag={flag} mayEdit={mayEdit} />)}
            </tbody>
          </table>
        )}
      </Card>
    </div>
  );
}
