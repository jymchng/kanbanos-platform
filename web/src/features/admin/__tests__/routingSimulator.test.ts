import { describe, expect, it } from "vitest";
import { matrixTasks, shortRecipients, splitList } from "../routingSimulator";

describe("routing simulator helpers", () => {
  it("builds the priority × type matrix in order", () => {
    const matrix = matrixTasks(["high", "low"], ["bug", "task"]);
    expect(matrix.map((task) => `${task.priority}/${task.typeKey}`)).toEqual([
      "high/bug",
      "high/task",
      "low/bug",
      "low/task",
    ]);
  });

  it("caps the matrix", () => {
    expect(matrixTasks(["a", "b", "c"], ["1", "2", "3"], 4)).toHaveLength(4);
  });

  it("splits and dedupes lists", () => {
    expect(splitList(" a, b ,, a , c ")).toEqual(["a", "b", "c"]);
    expect(splitList("")).toEqual([]);
  });

  it("shortens recipient lists", () => {
    expect(shortRecipients([])).toBe("no recipients");
    expect(shortRecipients(["12345678-aaaa"])).toBe("12345678");
    expect(shortRecipients(["12345678-aaaa", "87654321-bbbb"])).toBe("12345678 +1");
  });
});
