import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { beforeEach, describe, expect, it, vi } from "vitest";
import type { CursorPage, Identity, Page, Task, TaskType, WorkflowTransition } from "@/lib/api";

vi.mock("@/lib/api", async (importOriginal) => {
  const actual = await importOriginal<typeof import("@/lib/api")>();
  return { ...actual, listTaskTypes: vi.fn(), searchIdentities: vi.fn() };
});

import { listTaskTypes, searchIdentities } from "@/lib/api";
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

function renderDialog(onSubmit = vi.fn(), required = ["summary"]) {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  render(
    <QueryClientProvider client={client}>
      <TransitionDialog
        task={task}
        transition={{ ...transition, required_fields: required }}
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
          { key: "severity", label: "Severity", type: "single_select", options: [{ value: "low", label: "Low" }, { value: "high", label: "High" }] },
          { key: "labels", label: "Labels", type: "multi_select", options: ["a", "b", "c, d"].map((value) => ({ value, label: value.toUpperCase() })) },
          { key: "reviewers", label: "Reviewers", type: "user_reference" },
          { key: "tested", label: "Tested", type: "boolean" },
          { key: "effort", label: "Effort", type: "decimal" },
        ],
      },
    ];
    vi.mocked(listTaskTypes).mockResolvedValue(
      Object.assign(items, { items, total: 1, limit: 50, offset: 0 }) as unknown as Page<TaskType>,
    );
    const people = [{ id: "user-1", display_name: "Ada" }] as Identity[];
    vi.mocked(searchIdentities).mockResolvedValue(
      Object.assign([...people], { items: people, hasMore: false, nextCursor: null }) as unknown as CursorPage<Identity>,
    );
  });

  it("marks transition-required fields and blocks an empty submit", async () => {
    const onSubmit = renderDialog();
    expect(await screen.findByText("required")).toBeTruthy();
    expect(await screen.findAllByText("optional")).toHaveLength(5);

    await userEvent.click(screen.getByRole("button", { name: "Confirm move" }));
    expect(await screen.findByText("Required for this transition")).toBeTruthy();
    expect(onSubmit).not.toHaveBeenCalled();
  });

  it("submits the collected attribute values", async () => {
    const onSubmit = renderDialog();
    await userEvent.type(await screen.findByLabelText(/Summary/), "ready for review");
    await userEvent.selectOptions(screen.getByLabelText(/Severity/), "low");
    await userEvent.click(screen.getByRole("button", { name: "Confirm move" }));
    expect(onSubmit).toHaveBeenCalledWith({ summary: "ready for review", severity: "low" });
  });

  it("does not send optional attributes the user left alone", async () => {
    const onSubmit = renderDialog();
    await userEvent.type(await screen.findByLabelText(/Summary/), "ready for review");
    expect((await screen.findByRole<HTMLInputElement>("checkbox", { name: "A" })).checked).toBe(true);
    await userEvent.click(screen.getByRole("button", { name: "Confirm move" }));
    expect(onSubmit).toHaveBeenCalledWith({ summary: "ready for review" });
  });

  it("sends a required multi-select and user field as lists", async () => {
    const onSubmit = renderDialog(undefined, ["labels", "reviewers"]);
    await userEvent.click(await screen.findByRole("button", { name: "Ada" }));
    await userEvent.click(screen.getByRole("checkbox", { name: "A" }));
    await userEvent.click(screen.getByRole("checkbox", { name: "C, D" }));
    await userEvent.click(screen.getByRole("button", { name: "Confirm move" }));
    expect(onSubmit).toHaveBeenCalledWith({ labels: ["b", "c, d"], reviewers: ["user-1"] });
  });

  it("blocks a required list that is empty", async () => {
    const onSubmit = renderDialog(undefined, ["reviewers"]);
    await userEvent.click(await screen.findByRole("button", { name: "Confirm move" }));
    expect(await screen.findByText("Required for this transition")).toBeTruthy();
    expect(onSubmit).not.toHaveBeenCalled();
  });

  it("offers yes and no for a required boolean", async () => {
    const onSubmit = renderDialog(undefined, ["tested"]);
    const tested = await screen.findByLabelText(/Tested/);
    await userEvent.click(screen.getByRole("button", { name: "Confirm move" }));
    expect(onSubmit).not.toHaveBeenCalled(); // no answer is not a no
    await userEvent.selectOptions(tested, "No");
    await userEvent.click(screen.getByRole("button", { name: "Confirm move" }));
    expect(onSubmit).toHaveBeenCalledWith({ tested: false });
  });

  it("sends a changed decimal as a number", async () => {
    const onSubmit = renderDialog();
    await userEvent.type(await screen.findByLabelText(/Summary/), "ready");
    const effort = await screen.findByLabelText(/Effort/);
    await userEvent.clear(effort);
    await userEvent.type(effort, "3.5");
    await userEvent.click(screen.getByRole("button", { name: "Confirm move" }));
    expect(onSubmit).toHaveBeenCalledWith({ summary: "ready", effort: 3.5 });
  });
});
