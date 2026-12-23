import { cn } from "./cn";

export interface TabItem {
  key: string;
  label: string;
}

export interface TabsProps {
  items: TabItem[];
  value: string;
  onChange: (key: string) => void;
  className?: string;
}

export function Tabs({ items, value, onChange, className }: TabsProps) {
  return (
    <div className={cn("flex gap-1 overflow-x-auto border-b border-slate-800", className)} role="tablist">
      {items.map((item) => {
        const active = item.key === value;
        return (
          <button
            key={item.key}
            type="button"
            role="tab"
            aria-selected={active}
            onClick={() => onChange(item.key)}
            className={cn(
              "-mb-px whitespace-nowrap rounded-t border border-transparent px-3 py-2 font-mono text-[10px] font-bold uppercase tracking-label transition-colors",
              active
                ? "border-slate-800 border-b-slate-900 bg-slate-900 text-indigo-600 dark:text-indigo-300"
                : "text-slate-500 hover:bg-slate-900/60 hover:text-slate-200",
            )}
          >
            {item.label}
          </button>
        );
      })}
    </div>
  );
}
