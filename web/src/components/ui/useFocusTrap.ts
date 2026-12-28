import React, { useEffect, useRef } from "react";

const FOCUSABLE =
  "a[href], button:not([disabled]), input:not([disabled]), select:not([disabled]), textarea:not([disabled]), [tabindex]:not([tabindex='-1'])";

function focusableWithin(root: HTMLElement): HTMLElement[] {
  return [...root.querySelectorAll<HTMLElement>(FOCUSABLE)].filter((el) => {
    const cs = getComputedStyle(el);
    if (cs.display === "none" || cs.visibility === "hidden") return false;
    // jsdom has no layout, so getClientRects() is empty for every element.
    if (navigator.userAgent.includes("jsdom")) return !el.closest("[inert]");
    return el.getClientRects().length > 0 && !el.closest("[inert]");
  });
}

/**
 * Keeps keyboard focus inside a modal panel while it is open and gives focus
 * back to the opener when it closes. Modals that only set aria-modal still let
 * Tab walk into the page behind them, which is exactly what this prevents.
 */
export function useFocusTrap(open: boolean, panelRef: React.RefObject<HTMLElement | null>) {
  const restoreRef = useRef<HTMLElement | SVGElement | null>(null);

  useEffect(() => {
    if (!open) return;
    const node = panelRef.current;
    // The opener can be an SVG element: a card in the dependency graph.
    const opener = document.activeElement;
    restoreRef.current = opener instanceof HTMLElement || opener instanceof SVGElement ? opener : null;

    const items = node ? focusableWithin(node) : [];
    const target =
      node?.querySelector<HTMLElement>("[data-autofocus]") ??
      items.find((el) => !el.hasAttribute("data-dialog-close")) ??
      items[0] ??
      node;
    target?.focus();

    const onKeyDown = (event: KeyboardEvent) => {
      if (event.key !== "Tab" || !node) return;
      const items = focusableWithin(node);
      if (items.length === 0) {
        event.preventDefault();
        node.focus();
        return;
      }
      const first = items[0];
      const last = items[items.length - 1];
      const active = document.activeElement;
      const outside = !(active instanceof Node) || !node.contains(active);
      if (event.shiftKey && (outside || active === first)) {
        event.preventDefault();
        last.focus();
      } else if (!event.shiftKey && (outside || active === last)) {
        event.preventDefault();
        first.focus();
      }
    };

    document.addEventListener("keydown", onKeyDown, true);
    return () => {
      document.removeEventListener("keydown", onKeyDown, true);
      restoreRef.current?.focus();
    };
  }, [open, panelRef]);
}
