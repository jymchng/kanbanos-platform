import { afterEach, describe, expect, it, vi } from "vitest";
import { copyText } from "./clipboard";

function clipboard(writeText: (text: string) => Promise<void>) {
  Object.defineProperty(navigator, "clipboard", { value: { writeText }, configurable: true });
}

function execCommand(ok: boolean) {
  Object.defineProperty(document, "execCommand", { value: vi.fn(() => ok), configurable: true });
}

afterEach(() => {
  Object.defineProperty(navigator, "clipboard", { value: undefined, configurable: true });
  Reflect.deleteProperty(document, "execCommand");
});

describe("copyText", () => {
  it("uses the async clipboard when available", async () => {
    const writeText = vi.fn(async () => {});
    clipboard(writeText);
    await expect(copyText("hello")).resolves.toBe(true);
    expect(writeText).toHaveBeenCalledWith("hello");
  });

  it("falls back to execCommand when the async API rejects", async () => {
    clipboard(async () => { throw new Error("denied"); });
    execCommand(true);
    await expect(copyText("hello")).resolves.toBe(true);
    expect(document.execCommand).toHaveBeenCalledWith("copy");
  });

  it("reports failure when both paths fail", async () => {
    clipboard(async () => { throw new Error("denied"); });
    execCommand(false);
    await expect(copyText("hello")).resolves.toBe(false);
  });
});
