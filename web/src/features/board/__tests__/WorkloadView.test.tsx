import { fireEvent, render, screen } from "@testing-library/react";
import { describe, expect, it, vi } from "vitest";
import type { Card } from "@/lib/api";
import { WorkloadView } from "../WorkloadView";

const card = (overrides: Partial<Card> & { id: string }): Card => ({
  number: 1,
  title: "Card",
  type_key: "task",
  state_key: "todo",
  version: 1,
  ...overrides,
});

describe("WorkloadView", () => {
  it("explains an empty filtered view and clears the filters", () => {
    const clear = vi.fn();
    render(<WorkloadView cards={[]} filtersActive onClearFilters={clear} />);
    expect(screen.getByText("No workload to show")).toBeTruthy();
    expect(screen.getByText("No open cards match these filters.")).toBeTruthy();
    fireEvent.click(screen.getByRole("button", { name: "Clear filters" }));
    expect(clear).toHaveBeenCalledTimes(1);
  });

  it("highlights an overloaded assignee", () => {
    render(
      <WorkloadView
        cards={[
          card({ id: "1", number: 1, title: "Big one", assignee_ids: ["u1"], fields: { points: 9 } }),
        ]}
        assigneeName={() => "Ada"}
        capacity={8}
      />,
    );
    expect(screen.getByText("Ada")).toBeTruthy();
    expect(screen.getByText("overloaded")).toBeTruthy();
    expect(screen.getByText("1 over capacity")).toBeTruthy();
    expect(screen.getByText("9 / 8 pts")).toBeTruthy();
  });

  it("virtualizes a large tenant down to a bounded number of rows", () => {
    const cards = Array.from({ length: 500 }, (_, index) =>
      card({
        id: `card-${index}`,
        number: index + 1,
        title: `Card ${index + 1}`,
        assignee_ids: [`user-${index}`],
      }),
    );
    render(<WorkloadView cards={cards} assigneeName={(id) => id} />);
    expect(screen.getAllByTestId("workload-row").length).toBeLessThan(50);
    expect(screen.getByText(/500 assignees/)).toBeTruthy();
  });
});
