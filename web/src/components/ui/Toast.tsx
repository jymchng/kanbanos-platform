import { useEffect } from "react";
import { createPortal } from "react-dom";

export interface ToastProps {
  message: string;
  onClose: () => void;
  /** Auto-dismiss delay in milliseconds (default 4000). */
  duration?: number;
}

/**
 * Minimal toast notification: a transient status message rendered at the
 * bottom right of the viewport. The parent owns the message state.
 */
export function Toast({ message, onClose, duration = 4000 }: ToastProps) {
  useEffect(() => {
    const timer = window.setTimeout(onClose, duration);
    return () => window.clearTimeout(timer);
  }, [message, duration, onClose]);

  return createPortal(
    <div
      role="status"
      aria-live="polite"
      className="fixed bottom-4 right-4 z-[60] max-w-sm rounded-md border border-emerald-800/60 bg-emerald-950/95 px-4 py-2.5 text-xs text-emerald-100 shadow-2xl"
    >
      {message}
    </div>,
    document.body,
  );
}
