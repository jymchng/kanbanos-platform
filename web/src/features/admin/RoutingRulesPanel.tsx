import { useMemo, useState } from "react";
import { Badge, Button, Textarea } from "@/components/ui";
import { formatNumber } from "@/lib/format";
import { NamedIdsField } from "./access/NamedIdsField";
import {
  AlertRoute,
  applyRoutingAdd,
  normalizeAlertRoute,
  parseAlertRoutes,
  parseRouting,
  previewRoutingAdd,
  ROUTING_TEMPLATES,
  RoutingConflict,
  RoutingTemplateId,
  templateById,
} from "./routingRules";

export interface RoutingRulesPanelProps {
  /** Current routing rules as the JSON string the form submits. */
  value: string;
  onChange: (next: string) => void;
}

function criteriaLabel(route: AlertRoute): string {
  const parts: string[] = [];
  if (route.priorities?.length) parts.push(`priority ${route.priorities.join("/")}`);
  if (route.type_keys?.length) parts.push(`type ${route.type_keys.join("/")}`);
  if (route.assignee_ids?.length) parts.push(`assignee ${route.assignee_ids.join("/")}`);
  if (route.board_id) parts.push(`board ${route.board_id}`);
  return parts.length > 0 ? parts.join(" · ") : "catch-all";
}

function conflictsFor(conflicts: RoutingConflict[], index: number): RoutingConflict[] {
  return conflicts.filter((conflict) => conflict.index === index);
}

/**
 * Starter templates and a bulk-add form for alert routing rules. The preview
 * shows the exact evaluation order (first match wins) and blocks saving while
 * any rule is unreachable, duplicated or missing recipients.
 */
export function RoutingRulesPanel({ value, onChange }: RoutingRulesPanelProps) {
  const [recipient, setRecipient] = useState("");
  const [boardId, setBoardId] = useState("");
  const [assigneeId, setAssigneeId] = useState("");
  const [additions, setAdditions] = useState<AlertRoute[]>([]);
  const [bulkText, setBulkText] = useState("");
  const [error, setError] = useState<string | null>(null);
  const [notice, setNotice] = useState<string | null>(null);
  const [saving, setSaving] = useState(false);

  // Parse once per value change: the panels re-render on unrelated state
  // (draft rows, name edits, pin toggles) and used to re-parse the rule set.
  const { existing, existingError } = useMemo(() => {
    try {
      return { existing: parseRouting(value), existingError: null as string | null };
    } catch (e) {
      return {
        existing: [] as AlertRoute[],
        existingError: e instanceof Error ? e.message : "invalid routing JSON",
      };
    }
  }, [value]);

  const preview = useMemo(() => previewRoutingAdd(existing, additions), [existing, additions]);

  const addTemplate = (id: RoutingTemplateId) => {
    setNotice(null);
    setError(null);
    const template = templateById(id);
    let route = template?.build({ recipient, boardId, assigneeId });
    if (route) {
      try {
        route = normalizeAlertRoute(route);
      } catch (e) {
        setError(e instanceof Error ? e.message : "Template produced an invalid rule.");
        return;
      }
    }
    if (!route) {
      setError(
        template?.needs === "board"
          ? "Choose a recipient and a board for this template."
          : template?.needs === "assignee"
            ? "Choose a recipient and an assignee for this template."
            : "Choose a recipient for this template.",
      );
      return;
    }
    setAdditions((current) => [...current, route]);
  };

  const addBulk = () => {
    setError(null);
    setNotice(null);
    if (existingError) {
      setError(`Existing routing JSON is invalid (${existingError}). Fix it before adding rules.`);
      return;
    }
    try {
      const parsed: unknown = JSON.parse(bulkText);
      const routes = parseAlertRoutes(parsed);
      setAdditions((current) => [...current, ...routes]);
      setBulkText("");
    } catch (e) {
      setError(e instanceof Error ? e.message : "Bulk rules must be valid JSON.");
    }
  };

  const append = async () => {
    if (existingError) {
      setError(`Existing routing JSON is invalid (${existingError}). Fix it before appending.`);
      return;
    }
    setSaving(true);
    setError(null);
    setNotice(null);
    const result = await applyRoutingAdd(existing, additions, async (routes) => {
      onChange(JSON.stringify(routes, null, 2));
    });
    setSaving(false);
    if (!result.ok) {
      if (result.conflicts.length > 0) setError("Resolve the conflicts below before saving.");
      else setError(result.error instanceof Error ? result.error.message : "Could not save routing rules.");
      return;
    }
    setAdditions([]);
    setNotice(`Added ${formatNumber(additions.length)} rule${additions.length === 1 ? "" : "s"}.`);
  };

  return (
    <div className="space-y-3 rounded border border-slate-800 bg-slate-950/40 p-3">
      <div>
        <p className="text-xs font-semibold uppercase tracking-wide text-slate-400">Starter templates</p>
        <p className="mt-0.5 text-[11px] text-slate-500">
          Build a draft rule, then append the whole draft atomically.
        </p>
        <div className="mt-2 grid gap-2 sm:grid-cols-3">
          <NamedIdsField single kind="person" label="Recipient" ariaLabel="Template recipient" value={recipient} onChange={setRecipient} />
          <NamedIdsField single kind="board" label="Board (per board)" ariaLabel="Template board" value={boardId} onChange={setBoardId} />
          <NamedIdsField single kind="person" label="Assignee (per assignee)" ariaLabel="Template assignee" value={assigneeId} onChange={setAssigneeId} />
        </div>
        <div className="mt-2 flex flex-wrap gap-1.5">
          {ROUTING_TEMPLATES.map((template) => (
            <Button key={template.id} size="sm" variant="secondary" title={template.description} onClick={() => addTemplate(template.id)}>
              {template.name}
            </Button>
          ))}
        </div>
      </div>

      <div>
        <p className="text-xs font-semibold uppercase tracking-wide text-slate-400">Bulk add</p>
        <Textarea
          rows={2}
          className="mt-1 font-mono"
          placeholder='[{"priorities":["high"],"recipients":["<identity-id>"]}]'
          value={bulkText}
          onChange={(e) => setBulkText(e.target.value)}
          aria-label="Bulk routing rules JSON"
        />
        <div className="mt-1 flex justify-end">
          <Button
            size="sm"
            variant="outline"
            disabled={!bulkText.trim() || existingError !== null}
            title={existingError ? "Fix the existing routing JSON first" : undefined}
            onClick={addBulk}
          >
            Add to draft
          </Button>
        </div>
      </div>

      {additions.length > 0 ? (
        <div>
          <p className="text-xs font-semibold uppercase tracking-wide text-slate-400">Draft ({formatNumber(additions.length)})</p>
          <ul className="mt-1 space-y-1">
            {additions.map((route, index) => (
              <li key={index} className="flex items-center gap-2 rounded border border-slate-800 px-2 py-1 text-xs text-slate-300">
                <span className="min-w-0 flex-1 truncate">
                  {criteriaLabel(route)} → {route.recipients.join(", ") || "no recipients"}
                </span>
                <button
                  type="button"
                  aria-label={`Remove draft rule ${index + 1}`}
                  className="text-slate-500 hover:text-red-300"
                  onClick={() => setAdditions((current) => current.filter((_, i) => i !== index))}
                >
                  ×
                </button>
              </li>
            ))}
          </ul>
        </div>
      ) : null}

      <div>
        <p className="text-xs font-semibold uppercase tracking-wide text-slate-400">Preview (evaluation order)</p>
        {existingError ? (
          <p role="alert" className="mt-1 text-xs text-red-300">
            Existing routing JSON is invalid ({existingError}); fix it before appending.
          </p>
        ) : preview.routes.length === 0 ? (
          <p className="mt-1 text-xs text-slate-500">No routing rules yet.</p>
        ) : (
          <ol className="mt-1 space-y-1">
            {preview.routes.map((route, index) => {
              const conflicts = conflictsFor(preview.conflicts, index);
              const isNew = additions.includes(route);
              return (
                <li key={index} className="flex flex-wrap items-center gap-1.5 rounded border border-slate-800 px-2 py-1 text-xs">
                  <span className="font-mono text-[10px] text-slate-500">{index + 1}</span>
                  <span className="min-w-0 flex-1 truncate text-slate-300">
                    {criteriaLabel(route)} → {route.recipients.join(", ") || "no recipients"}
                  </span>
                  {isNew ? <Badge variant="indigo">new</Badge> : null}
                  {conflicts.map((conflict, i) => (
                    <Badge key={i} variant="red" title={conflict.message}>
                      {conflict.kind}
                    </Badge>
                  ))}
                </li>
              );
            })}
          </ol>
        )}
        {preview.reordered ? (
          <p className="mt-1 text-[11px] text-amber-300">Catch-all rules will be moved to the end.</p>
        ) : null}
      </div>

      {error ? <p className="text-xs text-red-300">{error}</p> : null}
      {notice ? <p className="text-xs text-emerald-300">{notice}</p> : null}

      <div className="flex justify-end">
        <Button size="sm" variant="primary" disabled={saving || additions.length === 0 || existingError !== null} onClick={() => void append()}>
          {saving ? "Appending…" : `Append ${additions.length ? formatNumber(additions.length) : ""} rule${additions.length === 1 ? "" : "s"}`.trim()}
        </Button>
      </div>
    </div>
  );
}
