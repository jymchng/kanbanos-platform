import { formatBody } from "./messagingHelpers";
import { cn } from "@/components/ui/cn";

export interface MessageBodyProps {
  body: unknown;
  className?: string;
}

/** Render a message body: strings as prose, structured values as formatted JSON. */
export function MessageBody({ body, className }: MessageBodyProps) {
  const view = formatBody(body);
  if (view.kind === "empty") {
    return <p className={cn("text-xs italic text-slate-500", className)}>Empty body</p>;
  }
  if (view.kind === "json") {
    return (
      <pre
        className={cn(
          "max-h-72 overflow-auto whitespace-pre-wrap break-words rounded border border-slate-800 bg-slate-950/70 px-2.5 py-2 font-mono text-[12px] leading-5 text-slate-300",
          className,
        )}
      >
        {view.text}
      </pre>
    );
  }
  return <p className={cn("whitespace-pre-wrap break-words text-[13px] leading-5 text-slate-200", className)}>{view.text}</p>;
}
