import { useRef } from "react";
import { ApiError, type BoardSnapshot } from "@/lib/api";
import { formatNumber } from "@/lib/format";
import type { BoardFilterSearch } from "./useBoardFilterSearch";

type Counts = Pick<BoardSnapshot, "truncated" | "limit" | "total">;

interface TruncatedBoardNoticeProps {
  snapshot?: Counts;
  /** The search of all cards that answers the board's filters. */
  search?: Omit<BoardFilterSearch, "answer"> & { answer?: Counts };
}

/** Says that the board has more cards than one snapshot holds. */
export function TruncatedBoardNotice({ snapshot, search }: TruncatedBoardNoticeProps) {
  const region = useRef<HTMLDivElement>(null);
  if (!snapshot?.truncated || snapshot.limit === undefined) return null;

  const loaded = formatNumber(snapshot.limit);
  const total = formatNumber(snapshot.total);
  let message = `Showing the newest ${loaded} of ${total} cards. Older cards are not shown, but filters find them. Column counts and WIP still include them.`;
  if (search?.active) {
    const { answer, searching, error } = search;
    if (error) {
      const reason = error instanceof ApiError ? ` (${error.message})` : "";
      message = answer
        ? `Could not refresh the search of all ${total} cards${reason}. The result may be outdated.`
        : `Could not search all ${total} cards${reason}. Showing matches among the newest ${loaded} only.`;
    } else if (searching || !answer) {
      message = `Searching all ${total} cards…`;
    } else {
      const shown = answer.truncated ? ` Showing the newest ${formatNumber(answer.limit)}.` : "";
      message = `${formatNumber(answer.total)} of ${total} cards match.${shown} WIP still counts every card.`;
    }
  }
  return (
    <div
      ref={region}
      tabIndex={-1}
      className="flex flex-wrap items-center gap-2 border-b border-amber-800 bg-amber-500/10 px-4 py-1.5 text-xs text-amber-300"
    >
      <p role="status">{message}</p>
      {search?.active && search.error ? (
        <button
          type="button"
          className="rounded-sm underline underline-offset-2 hover:text-amber-200"
          onClick={() => {
            // The button disappears; keep the keyboard position here.
            region.current?.focus();
            search.retry();
          }}
        >
          Retry
        </button>
      ) : null}
    </div>
  );
}
