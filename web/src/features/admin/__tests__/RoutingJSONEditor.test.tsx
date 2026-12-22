import { fireEvent, render, screen } from "@testing-library/react";
import { describe, expect, it, vi } from "vitest";
import { RoutingJSONEditor } from "../RoutingJSONEditor";
import type { JSONSchema } from "../routingSchema";

const schema: JSONSchema = {
  type: "array",
  items: {
    type: "object",
    required: ["recipients"],
    properties: {
      priorities: { type: "array", items: { type: "string" }, description: "Any of these priorities." },
      recipients: {
        type: "array",
        items: { type: "string", pattern: "^[0-9a-f-]{36}$" },
        description: "Identities that receive the alert.",
      },
    },
  },
};

describe("RoutingJSONEditor", () => {
  it("renders path-level hints for an invalid document", () => {
    render(<RoutingJSONEditor value={`[{"recipients":["bad"]}]`} onChange={() => {}} schema={schema} />);
    expect(screen.getByText("$[0].recipients[0]")).toBeTruthy();
    expect(screen.getByText(/Identities that receive the alert/)).toBeTruthy();
  });

  it("treats an empty optional value as an empty rule list", () => {
    render(<RoutingJSONEditor value="" onChange={() => {}} schema={schema} />);
    expect(screen.queryByText(/must be valid JSON/)).toBeNull();
    expect(screen.queryByText("$")).toBeNull();
  });

  it("reports invalid JSON at the root", () => {
    render(<RoutingJSONEditor value="{" onChange={() => {}} schema={schema} />);
    expect(screen.getByText("$")).toBeTruthy();
    expect(screen.getByText(/must be valid JSON/)).toBeTruthy();
  });

  it("inserts a field snippet from the hint buttons", () => {
    const onChange = vi.fn();
    render(<RoutingJSONEditor value="[]" onChange={onChange} schema={schema} />);

    fireEvent.click(screen.getByRole("button", { name: "Insert recipients" }));
    expect(onChange).toHaveBeenCalledTimes(1);
    expect(onChange.mock.calls[0][0]).toContain(`"recipients": []`);
  });
});
