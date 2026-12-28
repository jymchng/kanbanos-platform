import { describe, expect, it } from "vitest";
import { shortcutGroups } from "@/features/shell/shortcuts";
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

  it("lists the same keys for a focused card in the shortcut sheet", () => {
    const arrows: Record<string, string> = { "←": "arrowleft", "→": "arrowright" };
    const board = shortcutGroups().find((group) => group.context === "Board")!;
    const listed = new Map(
      board.shortcuts.flatMap(({ keys, label }) =>
        keys.map((key): [string, string] => [arrows[key] ?? key.toLowerCase(), label.toLowerCase()]),
      ),
    );
    for (const { keys } of BOARD_CARD_SHORTCUTS) {
      for (const key of keys) expect([...listed.keys()]).toContain(key.toLowerCase());
    }
    expect(listed.get("enter")).toContain("title");
    expect(listed.get("o")).toContain("open");
  });

  it("mentions every key and action in the sr-only help", () => {
    for (const shortcut of BOARD_CARD_SHORTCUTS) {
      for (const key of shortcut.keys) expect(BOARD_CARD_HELP).toContain(key);
      expect(BOARD_CARD_HELP).toContain(shortcut.help);
    }
    expect(BOARD_CARD_HELP).not.toMatch(/Enter to open/);
  });
});
