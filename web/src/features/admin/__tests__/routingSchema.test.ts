import { describe, expect, it } from "vitest";
import {
  fieldSnippet,
  fieldSuggestions,
  hintForPath,
  JSONSchema,
  schemaFields,
  validateRoutingDocument,
} from "../routingSchema";

const UUID = "^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$";

// The subset/shape published by RoutingRuleSchema in Go.
const schema: JSONSchema = {
  type: "array",
  items: {
    type: "object",
    additionalProperties: false,
    required: ["recipients"],
    properties: {
      enabled: { type: "boolean", description: "Disabled rules are skipped." },
      priorities: {
        type: "array",
        items: { type: "string", minLength: 1 },
        uniqueItems: true,
        description: "Match any of these priorities.",
      },
      board_id: { type: "string", pattern: UUID, description: "Match only this board." },
      recipients: {
        type: "array",
        minItems: 1,
        items: { type: "string", pattern: UUID },
        description: "Identities that receive the alert.",
      },
    },
  },
};

const valid = "a1000000-0000-4000-8000-000000000001";

describe("routing schema validation", () => {
  it("accepts a valid document", () => {
    expect(
      validateRoutingDocument([{ priorities: ["high"], recipients: [valid] }], schema),
    ).toEqual([]);
  });

  it("reports path-level issues for invalid fields", () => {
    const issues = validateRoutingDocument(
      [{ recipients: ["bad"], priorities: ["high", "high"], extra: true }],
      schema,
    );
    const paths = issues.map((issue) => issue.path);
    expect(paths).toContain("$[0].recipients[0]");
    expect(paths).toContain("$[0].priorities[1]");
    expect(paths).toContain("$[0].extra");
  });

  it("reports a missing required field at its path", () => {
    expect(validateRoutingDocument([{}], schema).map((issue) => issue.path)).toContain("$[0].recipients");
  });

  it("describes a path with the field hint", () => {
    expect(hintForPath(schema, "$[0].recipients[0]")).toContain("Identities that receive the alert.");
    expect(hintForPath(schema, "$[0].board_id")).toContain("Match only this board.");
  });

  it("lists fields, completions and snippets", () => {
    const fields = schemaFields(schema);
    expect(fields.map((field) => field.name)).toEqual(["enabled", "priorities", "board_id", "recipients"]);
    expect(fieldSuggestions(schema, "rec").map((field) => field.name)).toEqual(["recipients"]);
    expect(fieldSnippet(fields[0])).toBe(`"enabled": true`);
    expect(fieldSnippet(fields[3])).toBe(`"recipients": []`);
  });
});
