/**
 * Small window event bridge for commands owned by a page rather than the
 * shell. The palette lives in AppShell, while the board filter panel state is
 * local to BoardPage, so the action is dispatched as an event and the page
 * listens for it.
 */
export const TOGGLE_BOARD_FILTERS_EVENT = "kanbanos:toggle-board-filters";

export function requestToggleBoardFilters(): void {
  if (typeof window === "undefined") return;
  window.dispatchEvent(new Event(TOGGLE_BOARD_FILTERS_EVENT));
}
