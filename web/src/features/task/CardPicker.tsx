import { useState } from "react";
import type { Task } from "@/lib/api";
import { Button } from "@/components/ui/Button";
import { Input } from "@/components/ui/Input";
import { useCardSearch } from "./useCardSearch";

export interface CardPickerProps {
  workspaceId: string;
  label: string;
  /** Cards that make no sense here, such as the card itself. */
  excludeIds?: string[];
  /** Takes the focus when it appears. */
  autoFocus?: boolean;
  onChange: (taskId: string) => void;
}

const cardName = (task: Task) => `#${task.number} ${task.title}`;

/** Picks one card of the workspace by number or title. */
export function CardPicker({ workspaceId, label, excludeIds = [], autoFocus = true, onChange }: CardPickerProps) {
  const [text, setText] = useState("");
  const [chosen, setChosen] = useState<Task | null>(null);
  const [changing, setChanging] = useState(false);
  const takeFocus = autoFocus || changing;
  const search = useCardSearch(workspaceId, text);
  const cards = search.cards.filter((task) => !excludeIds.includes(task.id));

  const choose = (task: Task | null) => {
    setChosen(task);
    setChanging(task === null);
    onChange(task?.id ?? "");
  };

  if (chosen) {
    return (
      <div>
        <p className="text-xs text-slate-400">{label}</p>
        <div className="mt-1 flex items-center gap-2 text-sm text-slate-200">
          <span className="min-w-0 flex-1 break-words">{cardName(chosen)}</span>
          {/* Takes over the focus of the result that was just picked. */}
          <Button size="sm" variant="outline" autoFocus onClick={() => choose(null)}>
            Change
          </Button>
        </div>
      </div>
    );
  }
  return (
    <div>
      <label className="block text-xs text-slate-400">
        {label}
        <Input
          data-autofocus={takeFocus || undefined}
          autoFocus={takeFocus}
          className="mt-1"
          value={text}
          onChange={(event) => setText(event.target.value)}
          placeholder="Number or title"
        />
      </label>
      <ul aria-label="Matching cards" className="mt-1">
        {cards.map((task) => (
          <li key={task.id}>
            <button
              type="button"
              onClick={() => choose(task)}
              className="flex w-full items-center gap-2 rounded px-2 py-1.5 text-left text-sm text-slate-200 hover:bg-slate-800"
            >
              <span className="min-w-0 flex-1 truncate">{cardName(task)}</span>
              <span className="shrink-0 text-[11px] text-slate-500">{task.state_key}</span>
            </button>
          </li>
        ))}
      </ul>
      {search.failed ? (
        <p role="alert" className="mt-1 text-xs text-red-400">
          The search failed.{" "}
          <button type="button" className="underline underline-offset-2" onClick={search.retry}>
            Retry
          </button>
        </p>
      ) : (
        <p role="status" className="mt-1 text-xs text-slate-500">
          {search.pending ? "Searching…" : search.active && cards.length === 0 ? "No other card found." : ""}
        </p>
      )}
    </div>
  );
}
