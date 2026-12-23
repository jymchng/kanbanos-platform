import React, { useEffect, useRef } from "react";
import { createPortal } from "react-dom";
import { cn } from "./cn";
import { useFocusTrap } from "./useFocusTrap";

export interface DrawerProps {
  open: boolean;
  onClose: () => void;
  title?: React.ReactNode;
  children: React.ReactNode;
  footer?: React.ReactNode;
  widthClassName?: string;
}

export function Drawer({ open, onClose, title, children, footer, widthClassName = "max-w-md" }: DrawerProps) {
  const panelRef = useRef<HTMLElement>(null);
  useFocusTrap(open, panelRef);

  useEffect(() => {
    if (!open) return;
    const onKey = (event: KeyboardEvent) => {
      if (event.key !== "Escape" || event.defaultPrevented) return;
      const target = event.target as HTMLElement | null;
      if (target && (target.isContentEditable || ["INPUT", "TEXTAREA", "SELECT"].includes(target.tagName))) {
        return;
      }
      // The drawer itself is a dialog; any other modal dialog on top owns
      // Escape (attachment lightbox, cancel/reopen/conflict dialogs, ...).
      const nestedDialog = Array.from(
        document.querySelectorAll<HTMLElement>('[role="dialog"][aria-modal="true"]'),
      ).some((dialog) => dialog !== panelRef.current);
      if (nestedDialog) return;
      onClose();
    };
    window.addEventListener("keydown", onKey);
    return () => window.removeEventListener("keydown", onKey);
  }, [open, onClose]);

  useEffect(() => {
    if (!open) return;
    document.body.style.overflow = "hidden";
    return () => {
      document.body.style.overflow = "";
    };
  }, [open]);

  if (!open) return null;

  return createPortal(
    <div className="fixed inset-0 z-40 flex">
      <div className="absolute inset-0 bg-black/50" onClick={onClose} />
      <aside
        ref={panelRef}
        role="dialog"
        aria-modal="true"
        tabIndex={-1}
        aria-label={typeof title === "string" ? title : undefined}
        className={cn(
          "relative ms-auto flex h-full w-full flex-col border-s border-slate-700 bg-slate-900 shadow-2xl",
          widthClassName,
        )}
      >
        <div className="flex items-center justify-between gap-3 border-b border-slate-800 px-4 py-2.5">
          <div className="min-w-0 font-mono text-[11px] font-bold uppercase tracking-label text-slate-300">
            {title}
          </div>
          <button
            type="button"
            onClick={onClose}
            aria-label="Close panel"
            data-dialog-close
            className="rounded p-1 text-slate-500 hover:bg-slate-950 hover:text-slate-200"
          >
            <svg viewBox="0 0 20 20" fill="none" stroke="currentColor" strokeWidth="1.5" className="h-4 w-4">
              <path d="M5 5l10 10M15 5L5 15" strokeLinecap="round" />
            </svg>
          </button>
        </div>
        <div className="min-w-0 flex-1 overflow-y-auto px-4 py-4">{children}</div>
        {footer ? <div className="border-t border-slate-800 px-4 py-3">{footer}</div> : null}
      </aside>
    </div>,
    document.body,
  );
}
