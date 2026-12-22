import { FormEvent, useState } from "react";
import type { AgentTopic } from "@/lib/api";
import { Badge, Button, EmptyState, ErrorState, Input, SkeletonList } from "@/components/ui";
import { formatRelative } from "@/lib/format";

const TOPIC_RE = /^[A-Za-z0-9][A-Za-z0-9._:-]{0,127}$/;

export interface TopicManagerProps {
  topics: AgentTopic[];
  loading: boolean;
  error: unknown;
  onRetry: () => void;
  onSubscribe: (topic: string) => void;
  onUnsubscribe: (topic: string) => void;
  subscribing?: boolean;
  unsubscribingTopic?: string | null;
}

function errorText(error: unknown): string {
  if (error instanceof Error) return error.message;
  return error ? String(error) : "";
}

/** Topic subscriptions: a message to a topic reaches every subscriber at that moment. */
export function TopicManager({
  topics,
  loading,
  error,
  onRetry,
  onSubscribe,
  onUnsubscribe,
  subscribing,
  unsubscribingTopic,
}: TopicManagerProps) {
  const [topic, setTopic] = useState("");
  const [validation, setValidation] = useState<string | null>(null);

  function handleSubmit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    const value = topic.trim();
    if (!TOPIC_RE.test(value)) {
      setValidation("Use 1-128 letters, digits, '.', '_', ':' or '-', starting with a letter or digit.");
      return;
    }
    setValidation(null);
    onSubscribe(value);
    setTopic("");
  }

  return (
    <div className="space-y-3 p-3">
      <form onSubmit={handleSubmit} className="space-y-1.5">
        <label htmlFor="topic-subscribe" className="block font-mono text-[10px] uppercase tracking-label text-slate-500">
          Subscribe to a topic
        </label>
        <div className="flex gap-2">
          <Input
            id="topic-subscribe"
            value={topic}
            onChange={(event) => setTopic(event.target.value)}
            placeholder="build-events"
            aria-invalid={validation ? true : undefined}
            aria-describedby={validation ? "topic-error" : undefined}
            spellCheck={false}
          />
          <Button type="submit" variant="secondary" disabled={subscribing}>
            {subscribing ? "Joining…" : "Join"}
          </Button>
        </div>
        {validation ? (
          <p id="topic-error" role="alert" className="text-[11px] text-red-600">
            {validation}
          </p>
        ) : (
          <p className="text-[11px] text-slate-500">Topics are shared: anyone who can view the tenant can subscribe.</p>
        )}
      </form>

      <div className="border-t border-slate-800 pt-2">
        <p className="mb-1 font-mono text-[10px] uppercase tracking-label text-slate-500">Your subscriptions</p>
        {loading ? (
          <div aria-busy="true">
            <SkeletonList rows={2} />
          </div>
        ) : error ? (
          <ErrorState title="Could not load topics" description={errorText(error)} onRetry={onRetry} retryLabel="Retry" />
        ) : topics.length === 0 ? (
          <EmptyState title="No topics joined" description="Join a topic to receive messages sent to it." />
        ) : (
          <ul role="list" aria-label="Topic subscriptions" className="divide-y divide-slate-800">
            {topics.map((entry) => (
              <li key={entry.topic} className="flex items-center gap-2 py-2">
                <span className="min-w-0 flex-1">
                  <span className="block truncate text-[13px] font-medium text-slate-200">#{entry.topic}</span>
                  <span className="font-mono text-[10px] uppercase tracking-label text-slate-500">
                    joined {formatRelative(entry.created_at)}
                  </span>
                </span>
                <Badge variant="purple">topic</Badge>
                <Button
                  size="sm"
                  variant="ghost"
                  disabled={unsubscribingTopic === entry.topic}
                  onClick={() => onUnsubscribe(entry.topic)}
                >
                  {unsubscribingTopic === entry.topic ? "Leaving…" : "Leave"}
                </Button>
              </li>
            ))}
          </ul>
        )}
      </div>
    </div>
  );
}
