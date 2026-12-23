import { useState } from "react";
import { fireEvent, render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { describe, expect, it } from "vitest";
import { RoutingRuleEditor } from "../RoutingRuleEditor";

const id = (n: number) => `a1000000-0000-4000-8000-00000000000${n}`;

function Harness({ initial }: { initial: string }) {
  const [value, setValue] = useState(initial);
  return <RoutingRuleEditor value={value} onChange={setValue} />;
}

function rule(recipient: string, extra = "") {
  return `{"priorities":["high"]${extra},"recipients":["${recipient}"]}`;
}

describe("RoutingRuleEditor", () => {
  it("moves a rule with the keyboard controls", async () => {
    render(<Harness initial={`[${rule(id(1))},${rule(id(2))}]`} />);
    expect((screen.getByLabelText("Rule 1 recipients") as HTMLInputElement).value).toBe(id(1));

    await userEvent.click(screen.getByRole("button", { name: "Move rule 2 up" }));
    expect((screen.getByLabelText("Rule 1 recipients") as HTMLInputElement).value).toBe(id(2));
    expect((screen.getByLabelText("Rule 2 recipients") as HTMLInputElement).value).toBe(id(1));
  });

  it("keeps focus on the moved rule's control", async () => {
    render(<Harness initial={`[${rule(id(1))},${rule(id(2))},${rule(id(3))},${rule(id(4))}]`} />);

    await userEvent.click(screen.getByRole("button", { name: "Move rule 2 down" }));
    expect((screen.getByLabelText("Rule 3 recipients") as HTMLInputElement).value).toBe(id(2));
    expect(document.activeElement).toBe(screen.getByRole("button", { name: "Move rule 3 down" }));

    // Enter on the still-focused control moves the same rule again.
    await userEvent.keyboard("{Enter}");
    expect((screen.getByLabelText("Rule 4 recipients") as HTMLInputElement).value).toBe(id(2));
  });

  it("reorders with drag and drop", () => {
    render(<Harness initial={`[${rule(id(1))},${rule(id(2))}]`} />);

    fireEvent.dragStart(screen.getByTestId("routing-rule-handle-0"));
    fireEvent.dragOver(screen.getByTestId("routing-rule-1"));
    fireEvent.drop(screen.getByTestId("routing-rule-1"));

    expect((screen.getByLabelText("Rule 1 recipients") as HTMLInputElement).value).toBe(id(2));
    expect((screen.getByLabelText("Rule 2 recipients") as HTMLInputElement).value).toBe(id(1));
  });

  it("refuses to drop a catch-all above another enabled rule", () => {
    render(<Harness initial={`[${rule(id(1))},{"recipients":["${id(3)}"]}]`} />);

    fireEvent.dragStart(screen.getByTestId("routing-rule-handle-1"));
    fireEvent.drop(screen.getByTestId("routing-rule-0"));

    expect(screen.getByRole("alert").textContent).toMatch(/Catch-all rule must stay last/);
    expect((screen.getByLabelText("Rule 1 recipients") as HTMLInputElement).value).toBe(id(1));
  });

  it("keeps the JSON tab and the structured rules in sync", async () => {
    render(<Harness initial={`[${rule(id(1))}]`} />);

    await userEvent.click(screen.getByRole("tab", { name: "JSON" }));
    const json = screen.getByLabelText("Routing rules JSON") as HTMLTextAreaElement;
    fireEvent.change(json, {
      target: { value: `[{"type_keys":["bug"],"recipients":["${id(2)}"]}]` },
    });
    await userEvent.click(screen.getByRole("tab", { name: "Rules" }));

    expect((screen.getByLabelText("Rule 1 type keys") as HTMLInputElement).value).toBe("bug");
    expect((screen.getByLabelText("Rule 1 recipients") as HTMLInputElement).value).toBe(id(2));
  });
});
