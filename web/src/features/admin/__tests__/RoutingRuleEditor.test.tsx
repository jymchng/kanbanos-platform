import { useState } from "react";
import { fireEvent, render, screen, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { describe, expect, it, vi } from "vitest";
import { RoutingRuleEditor } from "../RoutingRuleEditor";

const id = (n: number) => `a1000000-0000-4000-8000-00000000000${n}`;

const client = new QueryClient();

function Harness({ initial }: { initial: string }) {
  const [value, setValue] = useState(initial);
  return (
    <QueryClientProvider client={client}>
      <RoutingRuleEditor value={value} onChange={setValue} />
    </QueryClientProvider>
  );
}

vi.stubGlobal("fetch", vi.fn(async () => new Response('{"data":[]}')));

/** The id of a rule's only recipient. */
const recipient = (rule: number, root: Pick<typeof screen, "getByRole"> = screen) =>
  within(root.getByRole("list", { name: `Chosen: Rule ${rule} recipients` })).getByRole("listitem").title;

function rule(recipient: string, extra = "") {
  return `{"priorities":["high"]${extra},"recipients":["${recipient}"]}`;
}

describe("RoutingRuleEditor", () => {
  it("moves a rule with the keyboard controls", async () => {
    render(<Harness initial={`[${rule(id(1))},${rule(id(2))}]`} />);
    expect(recipient(1)).toBe(id(1));

    await userEvent.click(screen.getByRole("button", { name: "Move rule 2 up" }));
    expect(recipient(1)).toBe(id(2));
    expect(recipient(2)).toBe(id(1));
  });

  it("keeps focus on the moved rule's control", async () => {
    render(<Harness initial={`[${rule(id(1))},${rule(id(2))},${rule(id(3))},${rule(id(4))}]`} />);

    await userEvent.click(screen.getByRole("button", { name: "Move rule 2 down" }));
    expect(recipient(3)).toBe(id(2));
    expect(document.activeElement).toBe(screen.getByRole("button", { name: "Move rule 3 down" }));

    // Enter on the still-focused control moves the same rule again.
    await userEvent.keyboard("{Enter}");
    expect(recipient(4)).toBe(id(2));
  });

  it("reorders with drag and drop and keeps focus on the moved rule's handle", () => {
    render(<Harness initial={`[${rule(id(1))},${rule(id(2))}]`} />);

    fireEvent.dragStart(screen.getByTestId("routing-rule-handle-0"));
    fireEvent.dragOver(screen.getByTestId("routing-rule-1"));
    fireEvent.drop(screen.getByTestId("routing-rule-1"));

    expect(recipient(1)).toBe(id(2));
    expect(recipient(2)).toBe(id(1));
    expect(document.activeElement).toBe(screen.getByTestId("routing-rule-handle-1"));
  });

  it("falls back to the opposite direction when the preferred control is disabled", async () => {
    render(<Harness initial={`[${rule(id(1))},${rule(id(2))}]`} />);

    await userEvent.click(screen.getByRole("button", { name: "Move rule 1 down" }));

    // The rule is last now: "down" is disabled, so focus lands on "up".
    expect(document.activeElement).toBe(screen.getByRole("button", { name: "Move rule 2 up" }));
  });

  it("keeps focus in the editor that was interacted with when two are mounted", async () => {
    render(
      <>
        <div data-testid="editor-a">
          <Harness initial={`[${rule(id(1))},${rule(id(2))}]`} />
        </div>
        <div data-testid="editor-b">
          <Harness initial={`[${rule(id(3))},${rule(id(4))},${rule(id(5))}]`} />
        </div>
      </>,
    );
    const editorB = within(screen.getByTestId("editor-b"));

    await userEvent.click(editorB.getByRole("button", { name: "Move rule 1 down" }));

    expect(recipient(2, editorB)).toBe(id(3));
    expect(document.activeElement).toBe(editorB.getByRole("button", { name: "Move rule 2 down" }));
  });

  it("refuses to drop a catch-all above another enabled rule", () => {
    render(<Harness initial={`[${rule(id(1))},{"recipients":["${id(3)}"]}]`} />);

    fireEvent.dragStart(screen.getByTestId("routing-rule-handle-1"));
    fireEvent.drop(screen.getByTestId("routing-rule-0"));

    expect(screen.getByRole("alert").textContent).toMatch(/Catch-all rule must stay last/);
    expect(recipient(1)).toBe(id(1));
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
    expect(recipient(1)).toBe(id(2));
  });
});
