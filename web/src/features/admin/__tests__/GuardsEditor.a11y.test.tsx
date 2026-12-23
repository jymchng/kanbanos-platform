import { fireEvent, render, screen } from "@testing-library/react";
import { describe, expect, it, vi } from "vitest";
import { GuardsEditor } from "../WorkflowDesignerPage";

describe("GuardsEditor accessible names", () => {
  it("names each guard control after its transition and position", () => {
    render(
      <GuardsEditor
        prefix="Transition 2"
        guards={[{ type: "field_not_empty", field: "priority" }]}
        onChange={vi.fn()}
      />,
    );

    expect(screen.getByLabelText("Transition 2 guard 1 type")).toBeTruthy();
    expect((screen.getByLabelText("Transition 2 guard 1 field") as HTMLInputElement).value).toBe("priority");
    expect(screen.getByRole("button", { name: "Remove Transition 2 guard 1" })).toBeTruthy();
  });

  it("reports guard edits", () => {
    const onChange = vi.fn();
    render(<GuardsEditor prefix="Transition 1" guards={[{ type: "field_not_empty", field: "" }]} onChange={onChange} />);

    fireEvent.change(screen.getByLabelText("Transition 1 guard 1 field"), { target: { value: "state" } });

    expect(onChange).toHaveBeenCalledWith([{ type: "field_not_empty", field: "state" }]);
  });
});
