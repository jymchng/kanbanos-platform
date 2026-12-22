// Client-side JSON Schema support for the raw routing editor. The schema is
// published by the Go routing model; this validates the subset it uses and
// turns it into field hints/autocomplete.

export interface SchemaIssue {
  path: string;
  message: string;
}

export type JSONSchema = Record<string, unknown>;

interface SchemaNode {
  type?: string;
  enum?: unknown[];
  pattern?: string;
  minLength?: number;
  minItems?: number;
  uniqueItems?: boolean;
  required?: string[];
  properties?: Record<string, SchemaNode>;
  items?: SchemaNode;
  additionalProperties?: boolean;
  description?: string;
  default?: unknown;
}

export interface SchemaField {
  name: string;
  type: string;
  description: string;
  pattern?: string;
}

function actualType(value: unknown): string {
  if (Array.isArray(value)) return "array";
  if (value === null) return "null";
  return typeof value;
}

function validateNode(value: unknown, node: SchemaNode, path: string, issues: SchemaIssue[]): void {
  if (node.type) {
    const actual = actualType(value);
    const matches =
      node.type === actual ||
      (node.type === "integer" && actual === "number" && Number.isInteger(value)) ||
      (node.type === "number" && actual === "number");
    if (!matches) {
      issues.push({ path, message: `must be ${node.type}` });
      return;
    }
  }
  if (node.enum && !node.enum.includes(value)) {
    issues.push({ path, message: `must be one of ${node.enum.join(", ")}` });
  }
  if (typeof value === "string") {
    if (node.minLength !== undefined && value.length < node.minLength) {
      issues.push({ path, message: `must be at least ${node.minLength} characters` });
    }
    if (node.pattern) {
      try {
        if (!new RegExp(node.pattern).test(value)) issues.push({ path, message: `must match ${node.pattern}` });
      } catch {
        // A broken published pattern is not the document's fault.
      }
    }
  }
  if (Array.isArray(value)) {
    if (node.minItems !== undefined && value.length < node.minItems) {
      issues.push({ path, message: `must have at least ${node.minItems} item(s)` });
    }
    if (node.uniqueItems) {
      const seen = new Set<string>();
      value.forEach((item, index) => {
        const key = JSON.stringify(item);
        if (seen.has(key)) issues.push({ path: `${path}[${index}]`, message: "must be unique" });
        seen.add(key);
      });
    }
    if (node.items) value.forEach((item, index) => validateNode(item, node.items!, `${path}[${index}]`, issues));
  }
  if (value !== null && typeof value === "object" && !Array.isArray(value)) {
    const object = value as Record<string, unknown>;
    for (const required of node.required ?? []) {
      if (!(required in object)) issues.push({ path: `${path}.${required}`, message: "is required" });
    }
    for (const [key, item] of Object.entries(object)) {
      const child = node.properties?.[key];
      if (child) validateNode(item, child, `${path}.${key}`, issues);
      else if (node.additionalProperties === false) {
        issues.push({ path: `${path}.${key}`, message: "is not an allowed field" });
      }
    }
  }
}

/** Validates a parsed document against the published routing schema. */
export function validateRoutingDocument(value: unknown, schema: JSONSchema): SchemaIssue[] {
  const issues: SchemaIssue[] = [];
  validateNode(value, schema as SchemaNode, "$", issues);
  return issues;
}

/** Walks a JSON path (`$[0].recipients[1]`) back to its schema node. */
export function describePath(schema: JSONSchema, path: string): SchemaNode | null {
  let node: SchemaNode | undefined = schema as SchemaNode;
  const rest = path.replace(/^\$/, "");
  const tokens = rest.match(/\.[A-Za-z0-9_]+|\[\d+\]/g) ?? [];
  for (const token of tokens) {
    if (!node) return null;
    if (token.startsWith(".")) node = node.properties?.[token.slice(1)];
    else node = node.items;
  }
  return node ?? null;
}

/** Human hint for an issue path, e.g. the nearest field description and pattern. */
export function hintForPath(schema: JSONSchema, path: string): string {
	let node: SchemaNode | undefined = schema as SchemaNode;
	let description = node.description ?? "";
	const rest = path.replace(/^\$/, "");
	const tokens = rest.match(/\.[A-Za-z0-9_]+|\[\d+\]/g) ?? [];
	for (const token of tokens) {
		if (!node) break;
		node = token.startsWith(".") ? node.properties?.[token.slice(1)] : node.items;
		if (node?.description) description = node.description;
	}
	const parts: string[] = [];
	if (description) parts.push(description);
	if (node?.pattern) parts.push(`pattern: ${node.pattern}`);
	return parts.join(" ");
}

/** Fields of the routing rule object, in schema order. */
export function schemaFields(schema: JSONSchema): SchemaField[] {
  const items = (schema as SchemaNode).items;
  const properties = items?.properties ?? {};
  return Object.entries(properties).map(([name, node]) => ({
    name,
    type: node.type ?? "any",
    description: node.description ?? "",
    pattern: node.pattern,
  }));
}

/** Field-name completions for a partially typed key. */
export function fieldSuggestions(schema: JSONSchema, prefix: string): SchemaField[] {
  const needle = prefix.trim().toLowerCase();
  return schemaFields(schema).filter((field) => field.name.toLowerCase().startsWith(needle));
}

/** Snippet inserted by the autocomplete control. */
export function fieldSnippet(field: SchemaField): string {
  switch (field.type) {
    case "boolean":
      return `"${field.name}": true`;
    case "array":
      return `"${field.name}": []`;
    case "object":
      return `"${field.name}": {}`;
    case "string":
      return `"${field.name}": ""`;
    default:
      return `"${field.name}": null`;
  }
}
