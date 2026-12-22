/** First-run tour copy. Each target must exist in the shell before its step shows. */
export interface TourStep {
  id: string;
  title: string;
  body: string;
  target: string;
}

export const TOUR_STEPS: TourStep[] = [
  {
    id: "command-palette",
    title: "Command palette",
    body: "Press ⌘K (Ctrl K) to jump to a board, task, page or action without leaving the keyboard.",
    target: '[data-tour="command-palette"]',
  },
  {
    id: "quick-add",
    title: "Quick add",
    body: "Press c anywhere outside a text field to create a task, or use this button.",
    target: '[data-tour="quick-add"]',
  },
  {
    id: "board-navigation",
    title: "Board navigation",
    body: "Every board in the workspace lives in this sidebar. Pick one to switch context.",
    target: '[data-tour="board-navigation"]',
  },
  {
    id: "undo-redo",
    title: "Undo and redo",
    body: "Bulk and inline changes can be undone with ⌘Z (Ctrl Z) and redone with ⇧⌘Z (Ctrl Shift Z). The history panel lists them.",
    target: '[data-tour="undo-redo"]',
  },
  {
    id: "cheat-sheet",
    title: "Shortcut cheat sheet",
    body: "Press ? at any time to see every shortcut grouped by context.",
    target: '[data-tour="shortcut-sheet"]',
  },
];
