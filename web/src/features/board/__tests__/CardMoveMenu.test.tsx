import { render, screen } from "@testing-library/react";
import { describe, expect, it } from "vitest";
import type { Card, WorkflowTransition } from "@/lib/api";
import { CardMoveMenu } from "../CardMoveMenu";

const card: Card = {
  id: "task-1",
  number: 1,
  title: "Fix login",
  type_key: "task",
  state_key: "backlog",
  version: 1,
};

const options: WorkflowTransition[] = [
  {
    key: "start",
    from: "backlog",
    to: "doing",
    label: "Start work",
    automatic_actions: [
      { type: "assign", assignee_ids: ["u1"] },
      { type: "comment", body: "moved automatically" },
    ],
  },
  { key: "finish", from: "doing", to: "done", label: "Finish" },
];

describe("CardMoveMenu", () => {
  it("shows the ordered automatic actions of each transition", () => {
    render(
      <CardMoveMenu
        card={card}
        options={options}
        columnLabel={(state) => state}
        pending={false}
        onChoose={() => {}}
        onClose={() => {}}
      />,
    );
    expect(screen.getByText("after: assign → comment")).toBeTruthy();
  });
});
