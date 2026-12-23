import { describe, expect, it } from "vitest";
import {
  BOARD_CARD_ARIA_KEYSHORTCUTS,
  BOARD_CARD_HELP,
  BOARD_CARD_SHORTCUTS,
} from "../boardCardShortcuts";

describe("board card shortcut metadata", () => {
  it("advertises every handled key exactly once", () => {
    const tokens = BOARD_CARD_ARIA_KEYSHORTCUTS.split(" ");
    const expected = BOARD_CARD_SHORTCUTS.flatMap((shortcut) => shortcut.keys);
    expect(tokens).toEqual(expected);
    expect(new Set(tokens).size).toBe(tokens.length);
  });

  it("mentions every key and action in the sr-only help", () => {
    for (const shortcut of BOARD_CARD_SHORTCUTS) {
      for (const key of shortcut.keys) expect(BOARD_CARD_HELP).toContain(key);
      expect(BOARD_CARD_HELP).toContain(shortcut.help);
    }
    expect(BOARD_CARD_HELP).not.toMatch(/Enter to open/);
  });
});
