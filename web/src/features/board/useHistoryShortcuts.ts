import { useEffect } from "react";

export interface HistoryShortcutHandlers {
  onUndo: () => void;
  onRedo: () => void;
  enabled?: boolean;
}

/** Text fields keep their native undo stack. */
export function isEditableShortcutTarget(target: EventTarget | null): boolean {
  const element = target as HTMLElement | null;
  if (!element || typeof element.tagName !== "string") return false;
  const tag = element.tagName.toLowerCase();
  return tag === "input" || tag === "textarea" || tag === "select" || element.isContentEditable === true;
}

/**
 * Binds Ctrl/Cmd+Z to undo and Ctrl/Cmd+Shift+Z to redo. Events from focused
 * inputs, modified with Alt, repeats and already-handled events are ignored.
 */
export function useHistoryShortcuts({ onUndo, onRedo, enabled = true }: HistoryShortcutHandlers): void {
  useEffect(() => {
    if (!enabled) return;
    const onKeyDown = (event: KeyboardEvent) => {
      if (event.defaultPrevented || event.repeat || event.altKey) return;
      if (!(event.metaKey || event.ctrlKey) || event.key.toLowerCase() !== "z") return;
      if (isEditableShortcutTarget(event.target)) return;
      event.preventDefault();
      if (event.shiftKey) onRedo();
      else onUndo();
    };
    window.addEventListener("keydown", onKeyDown);
    return () => window.removeEventListener("keydown", onKeyDown);
  }, [enabled, onUndo, onRedo]);
}
