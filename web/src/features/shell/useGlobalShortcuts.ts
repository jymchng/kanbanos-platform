import { useEffect } from "react";

export interface GlobalShortcutHandlers {
  onQuickAdd: () => void;
  onShortcutSheet: () => void;
  onToggleTheme: () => void;
  /** Board filter panel toggle; only registered when a board route provides it. */
  onToggleFilters?: () => void;
  enabled?: boolean;
}

/** Single-key shortcuts stay off while any overlay owns the screen. */
export function shortcutsEnabled(openOverlays: boolean[]): boolean {
  return !openOverlays.some(Boolean);
}

/** True when a key event would edit text, so single-key shortcuts must stay out. */
export function isTypingTarget(target: EventTarget | null): boolean {
  const element = target as HTMLElement | null;
  if (!element || typeof element.tagName !== "string") return false;
  const tag = element.tagName.toLowerCase();
  return (
    tag === "input" ||
    tag === "textarea" ||
    tag === "select" ||
    element.isContentEditable === true
  );
}

/**
 * Registers the shell-wide single-key shortcuts: `c` for quick-add, `?` for
 * the cheat sheet, `T` for the theme and `f` for board filters. Modified keys,
 * repeats and text fields are left alone so page-level handlers and typing
 * keep working.
 */
export function useGlobalShortcuts({
  onQuickAdd,
  onShortcutSheet,
  onToggleTheme,
  onToggleFilters,
  enabled = true,
}: GlobalShortcutHandlers): void {
  useEffect(() => {
    if (!enabled) return;
    const onKeyDown = (event: KeyboardEvent) => {
      if (event.defaultPrevented || event.repeat) return;
      if (event.metaKey || event.ctrlKey || event.altKey) return;
      if (isTypingTarget(event.target)) return;
      if (event.key === "?") {
        event.preventDefault();
        onShortcutSheet();
        return;
      }
      if (event.key === "c" || event.key === "C") {
        event.preventDefault();
        onQuickAdd();
        return;
      }
      if (event.key === "T") {
        event.preventDefault();
        onToggleTheme();
        return;
      }
      if ((event.key === "f" || event.key === "F") && onToggleFilters) {
        event.preventDefault();
        onToggleFilters();
      }
    };
    window.addEventListener("keydown", onKeyDown);
    return () => window.removeEventListener("keydown", onKeyDown);
  }, [enabled, onQuickAdd, onShortcutSheet, onToggleTheme, onToggleFilters]);
}
