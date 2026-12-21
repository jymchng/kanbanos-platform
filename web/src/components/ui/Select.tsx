import React from "react";
import { cn } from "./cn";

export function Select({ className, children, ...rest }: React.SelectHTMLAttributes<HTMLSelectElement>) {
  return (
    <select
      className={cn(
        "h-8 w-full rounded border border-slate-700 bg-slate-900 px-2 text-sm text-slate-100",
        "focus:border-indigo-600 focus:outline-none focus:ring-1 focus:ring-indigo-600",
        "disabled:cursor-not-allowed disabled:opacity-50",
        className,
      )}
      {...rest}
    >
      {children}
    </select>
  );
}
