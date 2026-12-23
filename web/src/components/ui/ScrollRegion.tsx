import React from "react";
import { cn } from "./cn";

export interface ScrollRegionProps {
  /** Describes the content for screen readers; required because the region is focusable. */
  label: string;
  className?: string;
  children: React.ReactNode;
}

/**
 * A scroll container that keyboard users can reach and scroll.
 *
 * Overflowing regions are only scrollable with the keyboard when they (or a
 * descendant) can take focus. Regions that hold plain text or tables have no
 * focusable child, so the container itself becomes a named, focusable region
 * with a visible focus ring.
 */
export function ScrollRegion({ label, className, children }: ScrollRegionProps) {
  return (
    <div
      role="region"
      aria-label={label}
      tabIndex={0}
      className={cn(
        "focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-indigo-500 focus-visible:ring-inset",
        className,
      )}
    >
      {children}
    </div>
  );
}
