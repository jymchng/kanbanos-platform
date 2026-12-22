import React from "react";
import { cn } from "./cn";

export const Textarea = React.forwardRef<HTMLTextAreaElement, React.TextareaHTMLAttributes<HTMLTextAreaElement>>(
  function Textarea({ className, ...rest }, ref) {
    return (
      <textarea
        ref={ref}
        className={cn(
          "w-full rounded border border-slate-700 bg-slate-900 px-2.5 py-2 text-sm text-slate-100 shadow-inner",
          "placeholder:text-slate-500 focus:border-indigo-600 focus:outline-none focus:ring-1 focus:ring-indigo-600",
          "disabled:cursor-not-allowed disabled:text-slate-500",
          className,
        )}
        {...rest}
      />
    );
  },
);
