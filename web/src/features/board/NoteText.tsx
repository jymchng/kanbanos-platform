import { cn } from "@/components/ui/cn";
import { parseNoteTokens, type CardTarget, type MentionTarget } from "./noteLinks";

export interface NoteTextProps {
  text: string;
  mentionOf?: (username: string) => MentionTarget | undefined;
  cardOf?: (number: number) => CardTarget | undefined;
  onMention?: (target: MentionTarget) => void;
  onCard?: (target: CardTarget) => void;
  className?: string;
}

/**
 * Renders a note with @mentions and #card links as chips. A target that no
 * longer resolves stays visible as a muted chip instead of disappearing or
 * becoming a broken link.
 */
export function NoteText({ text, mentionOf, cardOf, onMention, onCard, className }: NoteTextProps) {
  return (
    <span
      dir="auto" className={className}>
      {parseNoteTokens(text).map((token, index) => {
        if (token.kind === "text") return <span key={index}>{token.text}</span>;
        if (token.kind === "mention") {
          const target = mentionOf?.(token.username);
          if (!target) {
            return (
              <span
                key={index}
                title={`Unknown user @${token.username}`}
                aria-label={`Unknown user @${token.username}`}
                aria-disabled="true"
                className="mx-0.5 inline-flex rounded border border-slate-700 bg-slate-900 px-1 font-mono text-[10px] text-slate-500 line-through"
              >
                {token.raw}
              </span>
            );
          }
          return (
            <button
              key={index}
              type="button"
              title={target.displayName}
              aria-label={`Mention ${target.displayName}`}
              onClick={(event) => {
                event.stopPropagation();
                onMention?.(target);
              }}
              className={cn(
                "mx-0.5 inline-flex rounded border border-indigo-700 bg-indigo-950 px-1 font-mono text-[10px] text-indigo-300",
                "hover:border-indigo-500 hover:text-indigo-200 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-indigo-500",
              )}
            >
              {token.raw}
            </button>
          );
        }
        const target = cardOf?.(token.number);
        if (!target) {
          return (
            <span
              key={index}
              title={`Card #${token.number} is not on this board`}
              aria-label={`Card #${token.number} unavailable`}
              aria-disabled="true"
              className="mx-0.5 inline-flex rounded border border-slate-700 bg-slate-900 px-1 font-mono text-[10px] text-slate-500 line-through"
            >
              {token.raw}
            </span>
          );
        }
        return (
          <button
            key={index}
            type="button"
            title={target.title ?? `Card #${target.number}`}
            aria-label={`Open card #${target.number}${target.title ? `: ${target.title}` : ""}`}
            onClick={(event) => {
              event.stopPropagation();
              onCard?.(target);
            }}
            className={cn(
              "mx-0.5 inline-flex rounded border border-cyan-800 bg-cyan-950 px-1 font-mono text-[10px] text-cyan-300",
              "hover:border-cyan-600 hover:text-cyan-200 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-cyan-500",
            )}
          >
            {token.raw}
          </button>
        );
      })}
    </span>
  );
}
