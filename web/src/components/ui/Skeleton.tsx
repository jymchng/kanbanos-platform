import { cn } from "./cn";

export interface SkeletonProps {
  className?: string;
}

/** Pulsing placeholder block used while a query is loading. */
export function Skeleton({ className }: SkeletonProps) {
  return <div aria-hidden="true" className={cn("animate-pulse rounded bg-slate-800/80 forced-colors:border", className)} />;
}

export interface SkeletonTextProps {
  lines?: number;
  className?: string;
}

export function SkeletonText({ lines = 3, className }: SkeletonTextProps) {
  return (
    <div className={cn("space-y-1.5", className)}>
      {Array.from({ length: lines }).map((_, index) => (
        <Skeleton key={index} className={cn("h-3", index === lines - 1 ? "w-2/3" : "w-full")} />
      ))}
    </div>
  );
}

export function SkeletonList({ rows = 4, className }: { rows?: number; className?: string }) {
  return (
    <div className={cn("space-y-2", className)}>
      {Array.from({ length: rows }).map((_, index) => (
        <div key={index} className="rounded-md border border-slate-800 p-3">
          <Skeleton className="h-3 w-1/3" />
          <SkeletonText className="mt-2" lines={2} />
        </div>
      ))}
    </div>
  );
}
