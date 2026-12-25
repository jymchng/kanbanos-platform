import { getSessionIdentity, type TaskReaction } from "@/lib/api";
import { formatNumber } from "@/lib/format";

const PRESETS = ["👍", "❤️", "🎉"];

export interface ReactionBarProps {
  reactions: TaskReaction[];
  targetType: "task" | "comment";
  targetId: string;
  onToggle: (targetType: "task" | "comment", targetId: string, emoji: string) => void;
}

/** Compact emoji chips for one card or comment target. */
export function ReactionBar({ reactions, targetType, targetId, onToggle }: ReactionBarProps) {
  const me = getSessionIdentity()?.id ?? "";
  const mine = reactions.filter((reaction) => reaction.target_type === targetType && reaction.target_id === targetId);
  const counts = new Map<string, number>();
  for (const reaction of mine) counts.set(reaction.emoji, (counts.get(reaction.emoji) ?? 0) + 1);
  const emojis = Array.from(new Set([...PRESETS, ...counts.keys()]));
  return (
    <span className="inline-flex flex-wrap items-center gap-1" aria-label="Reactions">
      {emojis.map((emoji) => {
        const count = counts.get(emoji) ?? 0;
        const active = mine.some((reaction) => reaction.emoji === emoji && reaction.identity_id === me);
        return (
          <button
            key={emoji}
            type="button"
            aria-pressed={active}
            aria-label={`${active ? "Remove" : "Add"} ${emoji} reaction`}
            onClick={() => onToggle(targetType, targetId, emoji)}
            className={
              "rounded-full border px-1.5 py-0.5 text-[10px] leading-4 transition-colors " +
              (active
                ? "border-indigo-600 bg-indigo-950/70 text-indigo-200"
                : "border-slate-700 bg-slate-900 text-slate-400 hover:border-slate-600 hover:text-slate-200")
            }
          >
            {emoji}
            {count > 0 ? <span className="ml-0.5">{formatNumber(count)}</span> : null}
          </button>
        );
      })}
    </span>
  );
}
