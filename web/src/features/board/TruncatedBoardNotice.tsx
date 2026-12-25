import type { BoardSnapshot } from "@/lib/api";

/** Says that the board has more cards than one snapshot holds. */
export function TruncatedBoardNotice({ snapshot }: { snapshot?: Pick<BoardSnapshot, "truncated" | "limit" | "total"> }) {
  if (!snapshot?.truncated || snapshot.limit === undefined) return null;
  return (
    <p role="status" className="border-b border-amber-800 bg-amber-500/10 px-4 py-1.5 text-xs text-amber-300">
      Showing the newest {snapshot.limit.toLocaleString("en-US")} of {snapshot.total.toLocaleString("en-US")} cards.
      Older cards are not shown and filters do not search them. Column counts and WIP include every card.
    </p>
  );
}
