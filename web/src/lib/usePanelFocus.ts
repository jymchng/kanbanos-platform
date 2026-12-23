import { useEffect } from "react";
import type { RefObject } from "react";

const FOCUSABLE =
  "a[href], button:not([disabled]), input:not([disabled]), select:not([disabled]), textarea:not([disabled]), [tabindex]:not([tabindex='-1'])";

/**
 * Moves focus into a disclosure panel when it opens and returns it to the
 * trigger when it closes. Keeps keyboard users from being dropped on the body.
 */
export function usePanelFocus(
  open: boolean,
  panelRef: RefObject<HTMLElement | null>,
  triggerRef: RefObject<HTMLElement | null>,
): void {
  useEffect(() => {
    if (!open) return;
    const panel = panelRef.current;
    const first = panel?.querySelector<HTMLElement>(FOCUSABLE);
    (first ?? panel)?.focus();
    return () => {
      triggerRef.current?.focus();
    };
  }, [open, panelRef, triggerRef]);
}
