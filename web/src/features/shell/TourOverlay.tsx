import { useEffect, useRef, useState } from "react";
import { Button } from "@/components/ui/Button";
import { TOUR_STEPS } from "./tourSteps";

export interface TourOverlayProps {
  open: boolean;
  onClose: () => void;
}

/**
 * Dismissible first-run tour. It highlights the real target element with a
 * pointer-events-none box and shows a non-modal panel; there is deliberately
 * no focus trap, so Tab always keeps moving through the page.
 */
export function TourOverlay({ open, onClose }: TourOverlayProps) {
  const [index, setIndex] = useState(0);
  const [rect, setRect] = useState<DOMRect | null>(null);
  const panelRef = useRef<HTMLDivElement | null>(null);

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

  // Move focus to the panel for keyboard users, but never trap it there.
  useEffect(() => {
    if (open) panelRef.current?.focus();
  }, [open, index]);

  if (!open || !step) return null;

  const width = 320;
  const top = rect ? Math.max(8, Math.min(window.innerHeight - 200, rect.bottom + 8)) : 24;
  const left = rect ? Math.min(window.innerWidth - width - 8, Math.max(8, rect.left)) : 24;

  return (
    <>
      {rect ? (
        <div
          aria-hidden="true"
          className="pointer-events-none fixed z-[60] rounded border-2 border-indigo-400 bg-indigo-500/10 shadow-[0_0_0_9999px_rgba(2,6,23,0.45)]"
          style={{
            top: rect.top - 4,
            left: rect.left - 4,
            width: rect.width + 8,
            height: rect.height + 8,
          }}
        />
      ) : null}
      <div
        ref={panelRef}
        tabIndex={-1}
        role="dialog"
        aria-modal="false"
        aria-labelledby="tour-title"
        className="fixed z-[61] rounded border border-slate-700 bg-slate-900 p-3 shadow-2xl outline-none"
        style={{ top, left, width }}
      >
        <p className="font-mono text-[10px] uppercase tracking-label text-slate-500">
          Tour {index + 1} of {steps.length}
        </p>
        <h2 id="tour-title" className="mt-0.5 text-sm font-semibold text-slate-100">
          {step.title}
        </h2>
        <p className="mt-1 text-xs leading-5 text-slate-400">{step.body}</p>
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
    </>
  );
}
