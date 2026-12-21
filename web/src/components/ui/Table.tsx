import React from "react";
import { cn } from "./cn";

export function Table({ className, ...rest }: React.TableHTMLAttributes<HTMLTableElement>) {
  return (
    <div className="overflow-x-auto rounded border border-slate-800 bg-slate-900">
      <table className={cn("w-full text-left text-sm", className)} {...rest} />
    </div>
  );
}

export function TableHeader({ className, ...rest }: React.HTMLAttributes<HTMLTableSectionElement>) {
  return (
    <thead
      className={cn(
        "border-b-2 border-slate-800 bg-slate-950 font-mono text-[10px] uppercase tracking-label text-slate-500",
        className,
      )}
      {...rest}
    />
  );
}

export function TableBody({ className, ...rest }: React.HTMLAttributes<HTMLTableSectionElement>) {
  return <tbody className={cn("divide-y divide-slate-800", className)} {...rest} />;
}

export function TableRow({ className, ...rest }: React.HTMLAttributes<HTMLTableRowElement>) {
  return <tr className={cn("text-slate-200 transition-colors hover:bg-slate-950/70", className)} {...rest} />;
}

export function TableHead({ className, ...rest }: React.ThHTMLAttributes<HTMLTableCellElement>) {
  return <th className={cn("px-3 py-2 font-bold", className)} {...rest} />;
}

export function TableCell({ className, ...rest }: React.TdHTMLAttributes<HTMLTableCellElement>) {
  return <td className={cn("px-3 py-2 align-middle", className)} {...rest} />;
}
