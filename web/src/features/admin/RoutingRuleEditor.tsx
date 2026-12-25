import { DragEvent, useEffect, useMemo, useRef, useState } from "react";
import { Button, Input } from "@/components/ui";
import {
  emptyRoutingRule,
  isCatchAllRule,
  moveRule,
  moveRuleBy,
  parseRoutingRules,
  RoutingRuleDraft,
  serializeRoutingRules,
  validateRoutingRules,
} from "./routingRules";
import { NamedIdsField } from "./access/NamedIdsField";
import { RoutingJSONEditor } from "./RoutingJSONEditor";
import type { JSONSchema } from "./routingSchema";

export interface RoutingRuleEditorProps {
  /** Raw JSON shared with the rest of the form (the JSON tab edits it). */
  value: string;
  onChange: (value: string) => void;
  /** Published schema for the JSON tab's hints and path-level validation. */
  schema?: JSONSchema | null;
}

/**
 * Ordered routing rules with drag-and-drop and keyboard move up/down. The
 * structured list and the raw JSON tab are two views of the same `value`;
 * every structural edit serializes back to JSON immediately.
 */
export function RoutingRuleEditor({ value, onChange, schema = null }: RoutingRuleEditorProps) {
  const [mode, setMode] = useState<"rules" | "json">("rules");
  const [dragIndex, setDragIndex] = useState<number | null>(null);
  const [moveError, setMoveError] = useState<string | null>(null);
  const parsed = useMemo(() => parseRoutingRules(value), [value]);
  const rules = parsed.rules;
  const validation = useMemo(() => validateRoutingRules(rules), [rules]);

  const update = (next: RoutingRuleDraft[]) => {
    setMoveError(null);
    onChange(serializeRoutingRules(next));
  };

  const patch = (index: number, changes: Partial<RoutingRuleDraft>) =>
    update(rules.map((rule, position) => (position === index ? { ...rule, ...changes } : rule)));

  type MoveFocus = { index: number; kind: "up" | "down" | "handle" };
  const pendingFocus = useRef<MoveFocus | null>(null);
  const containerRef = useRef<HTMLDivElement>(null);

  // Index keys mean the button under the cursor would otherwise stay at the
  // old position and act on a different rule. Move focus with the rule.
  useEffect(() => {
    const pending = pendingFocus.current;
    if (!pending) return;
    pendingFocus.current = null;
    // Scope to this editor: several can be mounted at once (the routing
    // section stays behind the create-automation dialog).
    const scope = containerRef.current?.querySelector<HTMLElement>(`[data-testid="routing-rule-${pending.index}"]`);
    if (!scope) return;
    let target: HTMLElement | null = null;
    if (pending.kind === "handle") {
      target = scope.querySelector<HTMLElement>(`[data-testid="routing-rule-handle-${pending.index}"]`);
    } else {
      const preferred = scope.querySelector<HTMLButtonElement>(`[data-move-${pending.kind}]`);
      const other = scope.querySelector<HTMLButtonElement>(`[data-move-${pending.kind === "up" ? "down" : "up"}]`);
      target =
        preferred && !preferred.disabled
          ? preferred
          : other && !other.disabled
            ? other
            : scope.querySelector<HTMLElement>(`[data-testid="routing-rule-handle-${pending.index}"]`);
    }
    target?.focus();
  }, [rules]);

  const move = (from: number, to: number, kind: MoveFocus["kind"] = "handle") => {
    const result = moveRule(rules, from, to);
    if (result.error) {
      setMoveError(result.error);
      return;
    }
    setMoveError(null);
    pendingFocus.current = { index: to, kind };
    onChange(serializeRoutingRules(result.rules));
  };

  const keyboardMove = (index: number, delta: number) => {
    const result = moveRuleBy(rules, index, delta);
    if (result.error) {
      setMoveError(result.error);
      return;
    }
    setMoveError(null);
    pendingFocus.current = { index: index + delta, kind: delta > 0 ? "down" : "up" };
    onChange(serializeRoutingRules(result.rules));
  };

  const onDragStart = (event: DragEvent<HTMLElement>, index: number) => {
    setDragIndex(index);
    event.dataTransfer?.setData("text/plain", String(index));
    if (event.dataTransfer) event.dataTransfer.effectAllowed = "move";
  };

  const onDrop = (event: DragEvent<HTMLLIElement>, index: number) => {
    event.preventDefault();
    const raw = event.dataTransfer?.getData("text/plain");
    const from = dragIndex ?? (raw ? Number(raw) : null);
    setDragIndex(null);
    if (from !== null && Number.isInteger(from)) move(from, index);
  };

  return (
    <div ref={containerRef} className="space-y-2 rounded border border-slate-800 bg-slate-950/40 p-2">
      <div role="tablist" aria-label="Routing rule editor" className="flex gap-1">
        {(["rules", "json"] as const).map((tab) => (
          <button
            key={tab}
            type="button"
            role="tab"
            aria-selected={mode === tab}
            onClick={() => setMode(tab)}
            className={
              "rounded px-2 py-1 text-[11px] uppercase tracking-wide " +
              (mode === tab ? "bg-slate-800 text-indigo-300" : "text-slate-500 hover:text-slate-300")
            }
          >
            {tab === "rules" ? "Rules" : "JSON"}
          </button>
        ))}
      </div>

      {mode === "json" ? (
        <RoutingJSONEditor value={value} onChange={onChange} schema={schema} />
      ) : parsed.error ? (
        <p role="alert" className="text-[11px] text-red-300">{parsed.error} Fix it in the JSON tab.</p>
      ) : (
        <>
          <ol aria-label="Routing rules" className="space-y-2">
            {rules.map((rule, index) => (
              <li
                key={index}
                data-testid={`routing-rule-${index}`}
                onDragOver={(event) => event.preventDefault()}
                onDrop={(event) => onDrop(event, index)}
                className={
                  "rounded border bg-slate-900/60 p-2 " +
                  (dragIndex === index ? "border-indigo-500 opacity-60" : "border-slate-800")
                }
              >
                <div className="mb-1.5 flex flex-wrap items-center gap-1.5">
                  <span
                    draggable
                    tabIndex={0}
                    role="button"
                    aria-label={`Reorder rule ${index + 1}`}
                    data-testid={`routing-rule-handle-${index}`}
                    title="Drag to reorder"
                    onDragStart={(event) => onDragStart(event, index)}
                    onDragEnd={() => setDragIndex(null)}
                    className="cursor-grab px-1 text-slate-500"
                  >
                    ⠿
                  </span>
                  <span className="text-[11px] font-semibold uppercase tracking-wide text-slate-400">
                    Rule {index + 1}{isCatchAllRule(rule) ? " · catch-all" : ""}
                  </span>
                  <label className="flex items-center gap-1 text-[11px] text-slate-400">
                    <input
                      type="checkbox"
                      checked={rule.enabled}
                      onChange={(event) => patch(index, { enabled: event.target.checked })}
                    />
                    enabled
                  </label>
                  <Button
                    size="sm"
                    variant="ghost"
                    data-move-up
                    aria-label={`Move rule ${index + 1} up`}
                    disabled={index === 0}
                    onClick={() => keyboardMove(index, -1)}
                  >
                    ↑
                  </Button>
                  <Button
                    size="sm"
                    variant="ghost"
                    data-move-down
                    aria-label={`Move rule ${index + 1} down`}
                    disabled={index === rules.length - 1}
                    onClick={() => keyboardMove(index, 1)}
                  >
                    ↓
                  </Button>
                  <Button
                    size="sm"
                    variant="ghost"
                    className="ml-auto text-red-300"
                    aria-label={`Remove rule ${index + 1}`}
                    onClick={() => update(rules.filter((_, position) => position !== index))}
                  >
                    Remove
                  </Button>
                </div>
                <div className="grid gap-1.5 sm:grid-cols-2">
                  <label className="text-[10px] uppercase tracking-wide text-slate-500">
                    Priorities
                    <Input aria-label={`Rule ${index + 1} priorities`} value={rule.priorities} onChange={(event) => patch(index, { priorities: event.target.value })} />
                  </label>
                  <label className="text-[10px] uppercase tracking-wide text-slate-500">
                    Type keys
                    <Input aria-label={`Rule ${index + 1} type keys`} value={rule.typeKeys} onChange={(event) => patch(index, { typeKeys: event.target.value })} />
                  </label>
                  <NamedIdsField
                    kind="person"
                    label="Assignees"
                    ariaLabel={`Rule ${index + 1} assignees`}
                    value={rule.assigneeIds}
                    onChange={(assigneeIds) => patch(index, { assigneeIds })}
                  />
                  <NamedIdsField
                    single
                    kind="board"
                    label="Board"
                    ariaLabel={`Rule ${index + 1} board`}
                    value={rule.boardId}
                    onChange={(boardId) => patch(index, { boardId })}
                  />
                  <div className="sm:col-span-2">
                    <NamedIdsField
                      kind="person"
                      label="Recipients"
                      ariaLabel={`Rule ${index + 1} recipients`}
                      value={rule.recipients}
                      onChange={(recipients) => patch(index, { recipients })}
                    />
                  </div>
                </div>
              </li>
            ))}
          </ol>
          <Button size="sm" variant="secondary" onClick={() => update([...rules, emptyRoutingRule()])}>
            Add rule
          </Button>
        </>
      )}

      {moveError ? <p role="alert" className="text-[11px] text-red-300">{moveError}</p> : null}
      {validation.length > 0 ? (
        <ul aria-label="Routing validation" className="space-y-0.5">
          {validation.map((message, index) => (
            <li key={index} className="text-[11px] text-amber-300">{message}</li>
          ))}
        </ul>
      ) : null}
    </div>
  );
}
