import React from "react";
import { cn } from "./cn";

/**
 * Shared native select.
 *
 * Height is a minimum, not a fixed `h-9`: @tailwindcss/forms adds vertical
 * padding to native selects, so a fixed 36px box with a 20px line box clipped
 * the text (most visible on descenders like the "g" in "Engineering"). With
 * min-height plus explicit padding/line-height the text always fits and the
 * control keeps the same 36px header height.
 *
 * `cn()` only concatenates class names, so a caller width such as `w-56`
 * would be overridden by the base `w-full` (Tailwind emits `w-full` later).
 * When the caller supplies a width utility we omit the default.
 */
export function Select({ className, children, ...rest }: React.SelectHTMLAttributes<HTMLSelectElement>) {
  const hasWidthOverride = className?.split(/\s+/).some((entry) => /^w-/.test(entry)) ?? false;
  return (
    <select
      className={cn(
        "min-h-[36px] rounded-md border border-slate-700 bg-slate-900 py-1.5 pl-2.5 pr-8 text-sm leading-5 text-slate-100",
        !hasWidthOverride && "w-full",
        "focus:border-indigo-500 focus:outline-none focus:ring-1 focus:ring-indigo-500",
        "disabled:cursor-not-allowed disabled:opacity-50",
        className,
      )}
      {...rest}
    >
      {children}
    </select>
  );
}
