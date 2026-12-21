import React from "react";
import { cn } from "./cn";

const badgeVariants = {
  default: "border-slate-700 bg-slate-950 text-slate-300",
  indigo: "border-indigo-700 bg-indigo-950 text-indigo-300",
  green: "border-emerald-700 bg-emerald-950 text-emerald-300",
  red: "border-red-700 bg-red-950 text-red-300",
  amber: "border-amber-700 bg-amber-950 text-amber-300",
  blue: "border-blue-700 bg-blue-950 text-blue-300",
  purple: "border-purple-700 bg-purple-950 text-purple-300",
  slate: "border-slate-700 bg-slate-950 text-slate-500",
} as const;

export type BadgeVariant = keyof typeof badgeVariants;

export interface BadgeProps extends React.HTMLAttributes<HTMLSpanElement> {
  variant?: BadgeVariant;
}

export function Badge({ variant = "default", className, children, ...rest }: BadgeProps) {
  return (
    <span
      className={cn(
        "inline-flex items-center whitespace-nowrap rounded-sm border px-1.5 py-0.5 font-mono text-[10px] font-bold uppercase leading-4 tracking-wide",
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
