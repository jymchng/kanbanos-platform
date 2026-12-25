import { Link } from "react-router-dom";
import { formatNumber } from "@/lib/format";

interface HiddenTriageNoticeProps {
  /** Pending cards the board leaves out; the server omits it when there are none. */
  count?: number;
  workspaceId: string;
}

/** Says that cards with this board's id exist but still await a triage decision. */
export function HiddenTriageNotice({ count = 0, workspaceId }: HiddenTriageNoticeProps) {
  if (count <= 0) return null;
  return (
    <p className="border-b border-slate-800 bg-slate-900/60 px-4 py-1.5 text-xs text-slate-400">
      {count === 1 ? "1 card is" : `${formatNumber(count)} cards are`} waiting in triage and not shown on this board.{" "}
      <Link
        to={`/workspaces/${workspaceId}/triage`}
        className="font-medium text-slate-200 underline underline-offset-2 hover:text-slate-100"
      >
        Open Triage Inbox
      </Link>
    </p>
  );
}
