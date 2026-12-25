import { useEffect, useId, useRef, useState } from "react";
import { Button } from "@/components/ui/Button";
import { formatNumber } from "@/lib/format";
import { TOUR_STEPS } from "./tourSteps";
import { usePrefersReducedMotion } from "./usePrefersReducedMotion";

export interface TourOverlayProps {
  open: boolean;
  onClose: () => void;
}

/**
 * Dismissible first-run tour. It highlights the real target element with a
 * pointer-events-none box and shows a non-modal panel; there is deliberately
 * no focus trap, so Tab always keeps moving through the page. Focus enters the
 * panel for keyboard users and returns to the opener when the tour closes.
 */
export function TourOverlay({ open, onClose }: TourOverlayProps) {
  const [index, setIndex] = useState(0);
  const [rect, setRect] = useState<DOMRect | null>(null);
  const [announcement, setAnnouncement] = useState("");
  const panelRef = useRef<HTMLDivElement | null>(null);
  const previouslyFocused = useRef<HTMLElement | null>(null);
  const reducedMotion = usePrefersReducedMotion();
  const baseId = useId();
  const titleId = `${baseId}-title`;
  const bodyId = `${baseId}-body`;

  // Only steps whose anchor is on this page participate. Resolved after
  // mount so anchors rendered in the same commit are found.
  const [steps, setSteps] = useState<typeof TOUR_STEPS>([]);
  const step = steps[index];

  useEffect(() => {
    if (!open) {
      setSteps([]);
      return;
    }
    const resolved = TOUR_STEPS.filter((candidate) => document.querySelector(candidate.target));
    setSteps(resolved);
    setIndex(0);
    // Nothing to point at on this page: close instead of staying invisibly
    // open and surprising the user after a later navigation.
    if (resolved.length === 0) onClose();
  }, [open, onClose]);

  // Polite live region: the first render is empty, then the step text lands,
  // so each step change is announced once.
  useEffect(() => {
    if (!step) {
      setAnnouncement("");
      return;
    }
    setAnnouncement(`Step ${formatNumber(index + 1)} of ${formatNumber(steps.length)}: ${step.title}. ${step.body}`);
  }, [step, index, steps.length]);

  useEffect(() => {
    if (!open) return;
    const onKey = (event: KeyboardEvent) => {
      if (event.key !== "Escape") return;
      event.preventDefault();
      onClose();
    };
    window.addEventListener("keydown", onKey);
    return () => window.removeEventListener("keydown", onKey);
  }, [open, onClose]);

  useEffect(() => {
    if (!open || !step) return;
    const update = () => {
      const element = document.querySelector(step.target);
      setRect(element ? element.getBoundingClientRect() : null);
    };
    update();
    window.addEventListener("resize", update);
    window.addEventListener("scroll", update, true);
    return () => {
      window.removeEventListener("resize", update);
      window.removeEventListener("scroll", update, true);
    };
  }, [open, step]);

  // Remember the opener, move focus to the panel, and give it back on close.
  useEffect(() => {
    if (!open) return;
    previouslyFocused.current =
      document.activeElement instanceof HTMLElement ? document.activeElement : null;
    return () => {
      const opener = previouslyFocused.current;
      previouslyFocused.current = null;
      if (opener && document.contains(opener)) opener.focus();
    };
  }, [open]);

  // Non-trapping: focus lands in the panel, but Tab is never intercepted.
  useEffect(() => {
    if (open && step) panelRef.current?.focus();
  }, [open, index, step]);

  if (!open) return null;

  const width = 320;
  const top = rect ? Math.max(8, Math.min(window.innerHeight - 200, rect.bottom + 8)) : 24;
  const left = rect ? Math.min(window.innerWidth - width - 8, Math.max(8, rect.left)) : 24;

  return (
    <>
      <p className="sr-only" aria-live="polite" aria-atomic="true">
        {announcement}
      </p>
      {rect ? (
        <div
          aria-hidden="true"
          data-testid="tour-highlight"
          className="pointer-events-none fixed z-[60] rounded border-2 border-indigo-400 bg-indigo-500/10 shadow-[0_0_0_9999px_rgba(2,6,23,0.45)]"
          style={{
            top: rect.top - 4,
            left: rect.left - 4,
            width: rect.width + 8,
            height: rect.height + 8,
            transition: reducedMotion
              ? undefined
              : "top 200ms ease, left 200ms ease, width 200ms ease, height 200ms ease",
          }}
        />
      ) : null}
      {step ? (
        <div
          ref={panelRef}
          tabIndex={-1}
          role="dialog"
          aria-modal="false"
          aria-labelledby={titleId}
          aria-describedby={bodyId}
          className="fixed z-[61] rounded border border-slate-700 bg-slate-900 p-3 shadow-2xl outline-none"
          style={{ top, left, width }}
        >
          <div className="flex items-start gap-2">
            <div className="min-w-0 flex-1">
              <p className="font-mono text-[10px] uppercase tracking-label text-slate-500">
                Tour {formatNumber(index + 1)} of {formatNumber(steps.length)}
              </p>
              <h2 id={titleId} className="mt-0.5 text-sm font-semibold text-slate-100">
                {step.title}
              </h2>
            </div>
            <Button size="sm" variant="ghost" aria-label="Close tour" onClick={onClose}>
              ✕
            </Button>
          </div>
          <p id={bodyId} className="mt-1 text-xs leading-5 text-slate-400">
            {step.body}
          </p>
          <div className="mt-3 flex items-center gap-2">
            <Button size="sm" variant="ghost" onClick={onClose}>
              Skip
            </Button>
            <Button size="sm" variant="outline" disabled={index === 0} onClick={() => setIndex((i) => i - 1)}>
              Back
            </Button>
            {index === steps.length - 1 ? (
              <Button size="sm" className="ml-auto" onClick={onClose}>
                Done
              </Button>
            ) : (
              <Button size="sm" className="ml-auto" onClick={() => setIndex((i) => i + 1)}>
                Next
              </Button>
            )}
          </div>
        </div>
      ) : null}
    </>
  );
}
