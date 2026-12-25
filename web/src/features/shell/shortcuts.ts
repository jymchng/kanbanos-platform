/**
 * Shortcut catalogue for the `?` cheat sheet. Keep entries here rather than in
 * the sheet so the list stays easy to audit against the handlers that own them.
 */

export interface ShortcutEntry {
  keys: string[];
  label: string;
}

export interface ShortcutGroup {
  context: string;
  shortcuts: ShortcutEntry[];
}

export function shortcutGroups(): ShortcutGroup[] {
  return [
    {
      context: "Global",
      shortcuts: [
        { keys: ["⌘ K", "Ctrl K"], label: "Open the command palette" },
        { keys: ["c"], label: "Quick-add a task" },
        { keys: ["?"], label: "Show this shortcut sheet" },
        { keys: ["T"], label: "Switch theme (system / light / dark)" },
        { keys: ["Esc"], label: "Close the open dialog or drawer" },
      ],
    },
    {
      context: "Board",
      shortcuts: [
        { keys: ["o"], label: "Open the focused card" },
        { keys: ["Enter", "e"], label: "Edit the title of the focused card" },
        { keys: ["p"], label: "Edit the priority of the focused card" },
        { keys: ["d"], label: "Edit the due date of the focused card" },
        { keys: ["m"], label: "Move the focused card (menu)" },
        { keys: ["f"], label: "Toggle the filter panel" },
        { keys: ["←", "→"], label: "Move the focused card to the previous / next column" },
      ],
    },
    {
      context: "Dependency graph",
      shortcuts: [
        { keys: ["Enter"], label: "Open the focused card" },
        { keys: ["←", "→", "↑", "↓"], label: "Pan the graph" },
        { keys: ["+", "−"], label: "Zoom in / out" },
        { keys: ["0"], label: "Reset the pan and zoom" },
      ],
    },
    {
      context: "Review queue",
      shortcuts: [
        { keys: ["j", "k"], label: "Next / previous item" },
        { keys: ["↑", "↓"], label: "Next / previous item" },
        { keys: ["a"], label: "Approve" },
        { keys: ["r"], label: "Request changes" },
        { keys: ["x"], label: "Select item" },
        { keys: ["b"], label: "Bulk verdict" },
        { keys: ["/"], label: "Focus the filter" },
        { keys: ["Enter"], label: "Open task" },
      ],
    },
    {
      context: "Task drawer",
      shortcuts: [
        { keys: ["⌘ Enter", "Ctrl Enter"], label: "Post a comment or reply" },
        { keys: ["Esc"], label: "Close the drawer" },
      ],
    },
    {
      context: "Command palette",
      shortcuts: [
        { keys: ["↑", "↓"], label: "Move the selection" },
        { keys: ["Home", "End"], label: "Jump to the first / last result" },
        { keys: ["Enter"], label: "Run the selected command" },
        { keys: ["Esc"], label: "Close the palette" },
      ],
    },
  ];
}
