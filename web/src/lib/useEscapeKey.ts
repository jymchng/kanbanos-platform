import { useEffect, useRef } from "react";

export interface EscapeKeyOptions {
  /**
   * Ignore Escape while focus is in a text field, so the control can cancel its
   * own edit or clear its value first.
   */
  ignoreEditable?: boolean;
}

const EDITABLE = new Set(["INPUT", "TEXTAREA", "SELECT"]);

/**
 * Calls onEscape for an Escape keydown on window while active. Inactive
 * listeners are removed, and a handler that already called preventDefault
 * keeps ownership of the key (nested dialogs/editors).
 */
export function useEscapeKey(active: boolean, onEscape: () => void, options: EscapeKeyOptions = {}): void {
  const handler = useRef(onEscape);
  const ignoreEditable = options.ignoreEditable ?? false;

  useEffect(() => {
    handler.current = onEscape;
  }, [onEscape]);

  useEffect(() => {
    if (!active) return;
    const onKeyDown = (event: KeyboardEvent) => {
      if (event.key !== "Escape" || event.defaultPrevented) return;
      const target = event.target as HTMLElement | null;
      if (ignoreEditable && target && (target.isContentEditable || EDITABLE.has(target.tagName))) {
        return;
      }
      handler.current();
    };
    window.addEventListener("keydown", onKeyDown);
    return () => window.removeEventListener("keydown", onKeyDown);
  }, [active, ignoreEditable]);
}
