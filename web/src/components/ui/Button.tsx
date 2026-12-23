import React from "react";
import { cn } from "./cn";

export type ButtonVariant = "default" | "primary" | "secondary" | "outline" | "ghost" | "destructive" | "danger";
export type ButtonSize = "sm" | "md" | "lg" | "icon";

const variantClasses: Record<ButtonVariant, string> = {
  default: "border border-indigo-600 bg-indigo-600 text-white hover:bg-indigo-500 hover:border-indigo-500 dark:hover:bg-indigo-700 dark:hover:border-indigo-700",
  primary: "border border-indigo-600 bg-indigo-600 text-white hover:bg-indigo-500 hover:border-indigo-500 dark:hover:bg-indigo-700 dark:hover:border-indigo-700",
  secondary: "border border-slate-700 bg-slate-900 text-slate-100 hover:border-slate-600 hover:bg-slate-950",
  outline: "border border-slate-700 bg-transparent text-slate-200 hover:border-slate-600 hover:bg-slate-900",
  ghost: "border border-transparent text-slate-300 hover:bg-slate-900 hover:text-slate-100",
  // Destructive actions stay outline until deliberately engaged.
  destructive: "border border-red-600 bg-transparent text-red-600 hover:bg-red-600 hover:text-white dark:text-red-300",
  danger: "border border-red-600 bg-transparent text-red-600 hover:bg-red-600 hover:text-white dark:text-red-300",
};

const sizeClasses: Record<ButtonSize, string> = {
  sm: "h-7 px-2.5 text-[11px]",
  md: "h-8 px-3 text-xs",
  lg: "h-9 px-4 text-sm",
  icon: "h-8 w-8 p-0",
};

export interface ButtonProps extends React.ButtonHTMLAttributes<HTMLButtonElement> {
  variant?: ButtonVariant;
  size?: ButtonSize;
}

export const Button = React.forwardRef<HTMLButtonElement, ButtonProps>(function Button(
  { variant = "default", size = "md", className, type = "button", ...rest },
  ref,
) {
  return (
    <button
      ref={ref}
      type={type}
      className={cn(
        "inline-flex items-center justify-center gap-1.5 rounded font-medium tracking-wide transition-colors",
        "focus:outline-none focus-visible:ring-2 focus-visible:ring-indigo-600 focus-visible:ring-offset-1 focus-visible:ring-offset-slate-950",
        "disabled:cursor-not-allowed disabled:border-slate-700 disabled:bg-slate-900 disabled:text-slate-500",
        variantClasses[variant],
        sizeClasses[size],
        className,
      )}
      {...rest}
    />
  );
});
