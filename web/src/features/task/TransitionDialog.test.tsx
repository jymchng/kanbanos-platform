import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { beforeEach, describe, expect, it, vi } from "vitest";
import type { Page, Task, TaskType, WorkflowTransition } from "@/lib/api";

vi.mock("@/lib/api", async (importOriginal) => {
  const actual = await importOriginal<typeof import("@/lib/api")>();
  return { ...actual, listTaskTypes: vi.fn() };
});

import { listTaskTypes } from "@/lib/api";
import { TransitionDialog } from "./TransitionDialog";

const task = {
  id: "task-1",
  type_key: "task",
  attributes: { severity: "high", labels: ["a", "b"], effort: 2.5 },
} as unknown as Task;

const transition: WorkflowTransition = {
  key: "review",
  from: "in_progress",
  to: "in_review",
  label: "Request review",
  required_fields: ["summary"],
};

async function renderDialog(onSubmit = vi.fn()) {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  // The app has the task types cached by the time the dialog opens, so the
  // form starts with the card's stored values.
  client.setQueryData(["task-types"], await listTaskTypes());
  render(
    <QueryClientProvider client={client}>
      <TransitionDialog
        task={task}
        transition={transition}
        pending={false}
        onClose={() => {}}
        onSubmit={onSubmit}
      />
    </QueryClientProvider>,
  );
  return onSubmit;
}

describe("TransitionDialog", () => {
  beforeEach(() => {
    const items = [
      {
        key: "task",
        name: "Task",
        workflow_key: "software_dev",
        attribute_schema: [
          { key: "summary", label: "Summary", type: "string" },
          { key: "severity", label: "Severity", type: "string", options: ["low", "high"] },
          { key: "labels", label: "Labels", type: "multi_select" },
          { key: "effort", label: "Effort", type: "decimal" },
        ],
      },
    ];
    vi.mocked(listTaskTypes).mockResolvedValue(
      Object.assign(items, { items, total: 1, limit: 50, offset: 0 }) as unknown as Page<TaskType>,
    );
  });

  it("marks transition-required fields and blocks an empty submit", async () => {
    const onSubmit = await renderDialog();
    expect(await screen.findByText("required")).toBeTruthy();
    expect(await screen.findAllByText("optional")).toHaveLength(3);

    await userEvent.click(screen.getByRole("button", { name: "Confirm move" }));
    expect(await screen.findByText("Required for this transition")).toBeTruthy();
    expect(onSubmit).not.toHaveBeenCalled();
  });

  it("submits the collected attribute values", async () => {
    const onSubmit = await renderDialog();
    await userEvent.type(await screen.findByLabelText(/Summary/), "ready for review");
    await userEvent.selectOptions(screen.getByLabelText(/Severity/), "low");
    await userEvent.click(screen.getByRole("button", { name: "Confirm move" }));
    expect(onSubmit).toHaveBeenCalledWith({ summary: "ready for review", severity: "low" });
  });

  it("does not send optional attributes the user left alone", async () => {
    const onSubmit = await renderDialog();
    await userEvent.type(await screen.findByLabelText(/Summary/), "ready for review");
    expect(screen.getByLabelText<HTMLInputElement>(/Labels/).value).toBe("a,b");
    await userEvent.click(screen.getByRole("button", { name: "Confirm move" }));
    expect(onSubmit).toHaveBeenCalledWith({ summary: "ready for review" });
  });

  it("sends a changed decimal as a number", async () => {
    const onSubmit = await renderDialog();
    await userEvent.type(await screen.findByLabelText(/Summary/), "ready");
    const effort = await screen.findByLabelText(/Effort/);
    await userEvent.clear(effort);
    await userEvent.type(effort, "3.5");
    await userEvent.click(screen.getByRole("button", { name: "Confirm move" }));
    expect(onSubmit).toHaveBeenCalledWith({ summary: "ready", effort: 3.5 });
  });
});
