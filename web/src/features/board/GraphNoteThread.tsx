import { useState } from "react";
import type { ReactNode } from "react";
import { Badge } from "@/components/ui/Badge";
import { Button } from "@/components/ui/Button";
import { Input } from "@/components/ui/Input";
import { formatDate, formatNumber } from "@/lib/format";
import type { GraphAnnotation } from "./dependencyAnnotations";

export interface GraphNoteThreadProps {
  note: GraphAnnotation;
  onReply: (text: string) => void;
  onEditReply: (replyId: string, text: string) => void;
  onDeleteReply: (replyId: string) => void;
  onToggleResolved: () => void;
  /** Optional rich renderer shared with the note body (mentions, card links). */
  renderText?: (text: string) => ReactNode;
}

/**
 * Reply thread under a graph note: a collapsed reply count, the replies when
 * expanded, a reply composer and resolve/unresolve. The parent decides whether
 * a resolved thread is shown at all.
 */
export function GraphNoteThread({ note, onReply, onEditReply, onDeleteReply, onToggleResolved, renderText }: GraphNoteThreadProps) {
  const [expanded, setExpanded] = useState(false);
  const [draft, setDraft] = useState("");
  const [editingReplyId, setEditingReplyId] = useState<string | null>(null);
  const [editingText, setEditingText] = useState("");
  const [status, setStatus] = useState("");
  const count = note.replies.length;

  const submit = (event: React.FormEvent) => {
    event.preventDefault();
    const text = draft.trim();
    if (!text) return;
    onReply(text);
    setDraft("");
    // Show the new reply and tell screen readers it landed.
    setExpanded(true);
    setStatus("Reply added.");
  };

  return (
    <div className="mt-1 basis-full space-y-1">
      <p role="status" aria-live="polite" className="sr-only">
        {status}
      </p>
      <div className="flex flex-wrap items-center gap-2 text-[10px] text-slate-500">
        {note.resolved ? (
          <Badge variant="green" className="normal-case">
            resolved
          </Badge>
        ) : null}
        {count > 0 ? (
          <button
            type="button"
            aria-expanded={expanded}
            onClick={() => setExpanded((value) => !value)}
            className="rounded border border-slate-700 px-1.5 py-0.5 hover:border-slate-500 hover:text-slate-300"
          >
            {formatNumber(count)} {count === 1 ? "reply" : "replies"}
          </button>
        ) : null}
        <button
          type="button"
          onClick={onToggleResolved}
          className="rounded border border-slate-700 px-1.5 py-0.5 hover:border-slate-500 hover:text-slate-300"
        >
          {note.resolved ? "Unresolve" : "Resolve"}
        </button>
      </div>

      {expanded && count > 0 ? (
        <ul aria-label="Replies" className="space-y-1 border-s border-slate-800 ps-2">
          {note.replies.map((reply) => (
            <li key={reply.id} className="text-[11px]">
              {editingReplyId === reply.id ? (
                <div className="flex items-center gap-1.5">
                  <Input
                    value={editingText}
                    onChange={(event) => setEditingText(event.target.value)}
                    aria-label="Edit reply"
                    className="h-6 min-w-0 flex-1 py-0 text-xs"
                  />
                  <Button
                    size="sm"
                    variant="primary"
                    onClick={() => {
                      onEditReply(reply.id, editingText);
                      setEditingReplyId(null);
                    }}
                  >
                    Save
                  </Button>
                  <Button size="sm" variant="ghost" onClick={() => setEditingReplyId(null)}>
                    Cancel
                  </Button>
                </div>
              ) : (
                <div className="flex flex-wrap items-center gap-2">
                  <div dir="auto" className="min-w-0 flex-1 break-words text-slate-300">
                    {renderText ? renderText(reply.text) : reply.text}
                  </div>
                  <button
                    type="button"
                    aria-label={`Edit reply by ${reply.authorName || reply.authorId || "unknown"}`}
                    onClick={() => {
                      setEditingReplyId(reply.id);
                      setEditingText(reply.text);
                    }}
                    className="rounded border border-slate-700 px-1.5 py-0.5 text-[10px] text-slate-400 hover:border-slate-500 hover:text-slate-200"
                  >
                    Edit
                  </button>
                  <button
                    type="button"
                    aria-label={`Delete reply by ${reply.authorName || reply.authorId || "unknown"}`}
                    onClick={() => onDeleteReply(reply.id)}
                    className="rounded border border-slate-700 px-1.5 py-0.5 text-[10px] text-red-400 hover:border-red-500 hover:text-red-300"
                  >
                    Delete
                  </button>
                </div>
              )}
              <span className="text-[10px] text-slate-500">
                {reply.authorName || reply.authorId || "unknown"} · {formatDate(reply.createdAt)}
              </span>
            </li>
          ))}
        </ul>
      ) : null}

      <form onSubmit={submit} className="flex items-center gap-1.5">
        <Input
          value={draft}
          onChange={(event) => setDraft(event.target.value)}
          aria-label={`Reply to note by ${note.authorName || note.authorId || "unknown"}`}
          placeholder="Reply…"
          className="h-6 min-w-0 flex-1 py-0 text-xs"
        />
        <Button type="submit" size="sm" variant="outline" disabled={!draft.trim()}>
          Reply
        </Button>
      </form>
    </div>
  );
}
