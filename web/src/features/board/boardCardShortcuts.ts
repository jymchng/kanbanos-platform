// Single source of truth for the board card's keyboard affordances. BoardCard
// advertises these via aria-keyshortcuts and BoardPage's sr-only help text is
// generated from the same list, so the two cannot drift.

export interface BoardCardShortcut {
  /** Keys handled by BoardCard. */
  keys: string[];
  /** Human label for the help sentence. */
  help: string;
}

export const BOARD_CARD_SHORTCUTS: BoardCardShortcut[] = [
  { keys: ["Enter", "E"], help: "edit the title" },
  { keys: ["P"], help: "edit the priority" },
  { keys: ["D"], help: "edit the due date" },
  { keys: ["O"], help: "open the card" },
  { keys: ["M"], help: "open the move menu" },
  { keys: ["ArrowLeft", "ArrowRight"], help: "move between columns" },
];

/** Space-separated tokens for the WAI-ARIA aria-keyshortcuts attribute. */
export const BOARD_CARD_ARIA_KEYSHORTCUTS = BOARD_CARD_SHORTCUTS.flatMap((shortcut) => shortcut.keys).join(" ");

/** The sr-only sentence describing the same shortcuts. */
export const BOARD_CARD_HELP = BOARD_CARD_SHORTCUTS.map(
  (shortcut) => `${shortcut.keys.join("/")} to ${shortcut.help}`,
).join(", ") + ".";
