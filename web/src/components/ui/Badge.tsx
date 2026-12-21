import React from "react";
import { cn } from "./cn";

const badgeVariants = {
  default: "border-slate-700 bg-slate-800 text-slate-300",
  indigo: "border-indigo-700/50 bg-indigo-500/15 text-indigo-300",
  green: "border-emerald-700/50 bg-emerald-500/15 text-emerald-300",
  red: "border-red-700/50 bg-red-500/15 text-red-300",
  amber: "border-amber-700/50 bg-amber-500/15 text-amber-300",
  blue: "border-sky-700/50 bg-sky-500/15 text-sky-300",
  purple: "border-purple-700/50 bg-purple-500/15 text-purple-300",
  slate: "border-slate-700 bg-slate-800/70 text-slate-400",
} as const;

export type BadgeVariant = keyof typeof badgeVariants;

export interface BadgeProps extends React.HTMLAttributes<HTMLSpanElement> {
  variant?: BadgeVariant;
}

export function Badge({ variant = "default", className, children, ...rest }: BadgeProps) {
  return (
    <span
      className={cn(
        "inline-flex items-center whitespace-nowrap rounded border px-1.5 py-0.5 text-[10px] font-medium uppercase tracking-wide",
        badgeVariants[variant],
        className,
      )}
      {...rest}
    >
      {children}
    </span>
  );
}

export function priorityVariant(priority?: string): BadgeVariant {
  switch ((priority ?? "").toLowerCase()) {
    case "critical":
      return "red";
    case "high":
      return "amber";
    case "medium":
      return "blue";
    case "low":
      return "slate";
    default:
      return "default";
  }
}

export function stateVariant(state: string): BadgeVariant {
  switch (state.toLowerCase()) {
    case "done":
    case "completed":
    case "closed":
      return "green";
    case "blocked":
    case "failed":
      return "red";
    case "in_progress":
    case "inprogress":
    case "active":
      return "indigo";
    case "review":
    case "testing":
      return "purple";
    case "todo":
    case "backlog":
    case "new":
    case "draft":
      return "slate";
    default:
      return "default";
  }
}
