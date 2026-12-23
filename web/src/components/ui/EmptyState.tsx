import React from "react";

export interface EmptyStateProps {
  title: string;
  description?: string;
  action?: React.ReactNode;
}

export function EmptyState({ title, description, action }: EmptyStateProps) {
  return (
    <div className="flex flex-col items-center justify-center rounded border border-dashed border-slate-700 bg-slate-900/50 px-6 py-10 text-center">
      <span className="stamp mb-3 border-slate-600 text-slate-500">Empty drawer</span>
      <h2 className="text-sm font-semibold text-slate-200">{title}</h2>
      {description ? <p className="mt-1 max-w-sm text-xs leading-5 text-slate-500">{description}</p> : null}
      {action ? <div className="mt-4">{action}</div> : null}
    </div>
  );
}
