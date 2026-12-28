/**
 * The board and column of a `wip_limit_exceeded` trigger. Like the schedule,
 * they read and write the JSON text that the rule form keeps.
 */
import { useId } from "react";
import { useQuery } from "@tanstack/react-query";
import { listBoards } from "@/lib/api";
import { formatNumber } from "@/lib/format";
import { Choice, Labelled } from "./CreateTaskFields";
import { readConfig } from "./ScheduleFields";

interface WIPLimitConfig {
  board_id?: string;
  column_key?: string;
}

export function WIPLimitFields(props: { value: string; onChange: (value: string) => void; describedBy?: string }) {
  const hintId = useId();
  const config = readConfig<WIPLimitConfig>(props.value);
  const boards = useQuery({ queryKey: ["automation-boards"], queryFn: ({ signal }) => listBoards(undefined, signal) });
  const board = (boards.data ?? []).find((b) => b.id === config.board_id);
  const limited = (board?.columns ?? []).filter((c) => c.wip_limit != null);

  return (
    <fieldset
      aria-describedby={[props.describedBy, hintId].filter(Boolean).join(" ")}
      className="min-w-0 rounded border border-slate-800 p-3"
    >
      <legend className="px-1 text-xs text-slate-400">WIP limit</legend>
      {boards.isError ? (
        <p role="alert" className="mb-2 text-xs text-red-300">Could not load the boards: {boards.error.message}</p>
      ) : null}
      <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
        <Labelled label="Board">
          <Choice
            value={config.board_id}
            options={(boards.data ?? []).map((b) => [b.id, b.name])}
            empty="All boards"
            onChange={(board_id) => props.onChange(board_id ? JSON.stringify({ board_id }) : "")}
          />
        </Labelled>
        {config.board_id ? (
          <Labelled label="Column">
            <Choice
              value={config.column_key}
              options={limited.map((c) => [c.key, `${c.label} (limit ${formatNumber(c.wip_limit!)})`])}
              empty="All columns with a limit"
              onChange={(column_key) => props.onChange(JSON.stringify({ board_id: config.board_id, column_key }))}
            />
          </Labelled>
        ) : null}
      </div>
      {board && limited.length === 0 ? (
        <p role="status" className="mt-2 text-xs text-amber-300">
          No column of this board has a WIP limit. Set one in the board designer first.
        </p>
      ) : null}
      <p id={hintId} className="mt-2 text-xs text-slate-400">
        Runs once when a card puts a column over its limit, and again only after the column was back within it. The
        actions apply to that card.
      </p>
    </fieldset>
  );
}
