import { useRef } from "react";
import { Textarea } from "@/components/ui";
import {
  fieldSnippet,
  hintForPath,
  JSONSchema,
  schemaFields,
  SchemaIssue,
  validateRoutingDocument,
} from "./routingSchema";

export interface RoutingJSONEditorProps {
  value: string;
  onChange: (value: string) => void;
  /** Published schema; when absent only JSON syntax is checked. */
  schema: JSONSchema | null;
}

/**
 * Raw routing JSON editor with schema-driven field hints and autocomplete.
 * Invalid documents list every issue with its JSON path, the schema message
 * and the field's hint.
 */
export function RoutingJSONEditor({ value, onChange, schema }: RoutingJSONEditorProps) {
  const ref = useRef<HTMLTextAreaElement | null>(null);
  const fields = schema ? schemaFields(schema) : [];

  let parsed: unknown;
  let parseError: string | null = null;
  if (value.trim() === "") {
    // Routing rules are optional; an empty editor means no rules.
    parsed = [];
  } else {
    try {
      parsed = JSON.parse(value);
    } catch {
      parseError = "must be valid JSON";
    }
  }
  const issues: SchemaIssue[] = parseError
    ? [{ path: "$", message: parseError }]
    : schema
      ? validateRoutingDocument(parsed, schema)
      : [];

  const insert = (name: string) => {
    const field = fields.find((candidate) => candidate.name === name);
    if (!field) return;
    const snippet = fieldSnippet(field);
    const element = ref.current;
    const at = element?.selectionStart ?? value.length;
    onChange(value.slice(0, at) + snippet + value.slice(at));
    window.setTimeout(() => {
      element?.focus();
      element?.setSelectionRange(at + snippet.length, at + snippet.length);
    }, 0);
  };

  return (
    <div className="space-y-1.5">
      <Textarea
        ref={ref}
        aria-label="Routing rules JSON"
        rows={5}
        className="font-mono"
        placeholder='[{"priorities":["critical"],"recipients":["<identity-id>"]}]'
        value={value}
        onChange={(event) => onChange(event.target.value)}
      />

      {fields.length > 0 ? (
        <div className="flex flex-wrap items-center gap-1" aria-label="Routing field hints">
          <span className="text-[10px] uppercase tracking-wide text-slate-500">Fields:</span>
          {fields.map((field) => (
            <button
              key={field.name}
              type="button"
              title={`${field.description}${field.pattern ? ` (${field.pattern})` : ""}`}
              aria-label={`Insert ${field.name}`}
              onClick={() => insert(field.name)}
              className="rounded border border-slate-700 bg-slate-900 px-1.5 py-0.5 font-mono text-[10px] text-slate-300 hover:border-slate-500"
            >
              {field.name}
              <span className="ml-1 text-slate-600">{field.type}</span>
            </button>
          ))}
        </div>
      ) : (
        <p className="text-[10px] text-slate-500">Schema hints unavailable; JSON syntax is still checked.</p>
      )}

      {issues.length > 0 ? (
        <ul aria-label="Routing schema issues" className="space-y-0.5">
          {issues.map((issue, index) => {
            const hint = schema ? hintForPath(schema, issue.path) : "";
            return (
              <li key={`${issue.path}-${index}`} className="text-[11px] text-red-300">
                <code>{issue.path}</code>: {issue.message}
                {hint ? <span className="text-slate-500"> — {hint}</span> : null}
              </li>
            );
          })}
        </ul>
      ) : null}
    </div>
  );
}
