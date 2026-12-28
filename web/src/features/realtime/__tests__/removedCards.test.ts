import { QueryClient } from "@tanstack/react-query";
import { expect, it } from "vitest";
import { forgetRemovedCard } from "../removedCards";

it("forgets a card that moved out of sight and reloads the lists", () => {
  const client = new QueryClient();
  const keys = [["task", "t1"], ["task-comments", "t1"], ["task", "t2"], ["tasks", "w1"], ["board-snapshot", "b1"]];
  const fill = () => keys.forEach((key) => client.setQueryData(key, "x"));
  const state = () => keys.map((key) => (client.getQueryData(key) === undefined ? "gone" : client.getQueryState(key)?.isInvalidated ? "stale" : "kept"));

  fill();
  forgetRemovedCard(client, { type: "task.updated", aggregate_id: "t1" });
  expect(state()).toEqual(["kept", "kept", "kept", "kept", "kept"]);
  forgetRemovedCard(client, { type: "task.updated", aggregate_id: "t1", removed: true });
  expect(state()).toEqual(["gone", "gone", "kept", "stale", "stale"]);
});
