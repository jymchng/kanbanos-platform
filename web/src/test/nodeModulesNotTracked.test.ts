import { execFileSync } from "node:child_process";
import { describe, expect, it } from "vitest";

// Runs from web/; the repository root is one level up.
function git(args: string[]): string {
  return execFileSync("git", args, { cwd: "..", encoding: "utf8" });
}

describe("web/node_modules", () => {
  it("is not tracked", () => {
    // A committed node_modules (even as a symlink) blocks merges in every
    // other worktree and leaks a machine-specific path into the repo.
    expect(git(["ls-files", "--", "web/node_modules"]).trim()).toBe("");
  });

  it("is ignored, including when it is a symlink", () => {
    expect(() => git(["check-ignore", "-q", "web/node_modules"])).not.toThrow();
  });
});
