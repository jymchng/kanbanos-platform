import { useEffect, useId, useMemo, useRef, useState } from "react";
import type { KeyboardEvent } from "react";
import { useInfiniteQuery } from "@tanstack/react-query";
import { Button } from "@/components/ui/Button";
import { Input } from "@/components/ui/Input";
import { Identity, searchIdentities } from "@/lib/api";

const PAGE_SIZE = 20;
const SEARCH_DEBOUNCE_MS = 250;

export interface AssigneePickerProps {
  /** Search only runs while the picker (the filter panel) is open. */
  open: boolean;
  selectedIds: string[];
  onToggle: (identityId: string) => void;
  /** Offers only identities of this type; all when omitted. */
  type?: "human" | "agent";
}

function identityName(identity: Identity): string {
  return identity.display_name || identity.username || identity.id;
}

/** Status line under the results: an error must never read as "no matches". */
export function AssigneeSearchStatus({
  error,
  pending,
  count,
  onRetry,
}: {
  error: boolean;
  pending: boolean;
  count: number;
  onRetry: () => void;
}) {
  if (error) {
    return (
      <span role="alert" className="flex items-center gap-1.5 text-[11px] text-red-400">
        Could not search members.
        <button
          type="button"
          className="underline underline-offset-2 hover:text-red-300"
          onClick={onRetry}
        >
          Retry
        </button>
      </span>
    );
  }
  if (pending) return <span className="text-[11px] text-slate-500">Searching…</span>;
  if (count === 0) return <span className="text-[11px] text-slate-600">No members found</span>;
  return null;
}

/**
 * Server-backed assignee search. The identity directory can be far larger
 * than one page, so the picker asks the API for matches instead of loading
 * the whole directory into the browser.
 */
export function AssigneePicker({ open, selectedIds, onToggle, type }: AssigneePickerProps) {
  const [term, setTerm] = useState("");
  const [search, setSearch] = useState("");
  const resultsRef = useRef<HTMLDivElement | null>(null);
  const hintId = useId();

  useEffect(() => {
    if (!open) {
      // Drop both the typed and the debounced term so reopening the picker
      // never queries the previous search.
      setTerm("");
      setSearch("");
      return;
    }
    const timer = window.setTimeout(() => setSearch(term.trim()), SEARCH_DEBOUNCE_MS);
    return () => window.clearTimeout(timer);
  }, [open, term]);

  const matches = useInfiniteQuery({
    queryKey: ["assignee-search", search, type],
    queryFn: ({ pageParam, signal }) =>
      searchIdentities({ type, q: search || undefined, limit: PAGE_SIZE, cursor: pageParam ?? undefined }, signal),
    initialPageParam: undefined as string | undefined,
    getNextPageParam: (lastPage) => (lastPage.hasMore ? lastPage.nextCursor ?? undefined : undefined),
    enabled: open,
  });

  const results = useMemo(() => {
    const seen = new Set<string>();
    const out: Identity[] = [];
    for (const page of matches.data?.pages ?? []) {
      for (const identity of page.items) {
        if (seen.has(identity.id)) continue;
        seen.add(identity.id);
        out.push(identity);
      }
    }
    return out;
  }, [matches.data]);

  const resultButtons = () =>
    Array.from(resultsRef.current?.querySelectorAll<HTMLButtonElement>("[data-assignee-result]") ?? []);

  const focusResult = (target: number | "first" | "last") => {
    const buttons = resultButtons();
    if (buttons.length === 0) return;
    const current = buttons.indexOf(document.activeElement as HTMLButtonElement);
    let next: number;
    if (target === "first") next = 0;
    else if (target === "last") next = buttons.length - 1;
    else if (current < 0) next = target > 0 ? 0 : buttons.length - 1;
    else next = (current + target + buttons.length) % buttons.length;
    buttons[next]?.focus();
  };

  const onKeyDown = (event: KeyboardEvent<HTMLDivElement>) => {
    if (resultButtons().length === 0) return;
    const onResult = event.target instanceof HTMLElement && event.target.hasAttribute("data-assignee-result");
    switch (event.key) {
      case "ArrowDown":
        event.preventDefault();
        focusResult(1);
        break;
      case "ArrowUp":
        event.preventDefault();
        focusResult(-1);
        break;
      case "ArrowRight":
        if (!onResult) return;
        event.preventDefault();
        focusResult(1);
        break;
      case "ArrowLeft":
        if (!onResult) return;
        event.preventDefault();
        focusResult(-1);
        break;
      case "Home":
        if (!onResult) return;
        event.preventDefault();
        focusResult("first");
        break;
      case "End":
        if (!onResult) return;
        event.preventDefault();
        focusResult("last");
        break;
      default:
        break;
    }
  };

  if (!open) return null;

  return (
    <div className="mt-1 w-full space-y-1.5" onKeyDown={onKeyDown}>
      <Input
        value={term}
        onChange={(event) => setTerm(event.target.value)}
        placeholder="Search all members…"
        aria-label="Search assignees"
        aria-describedby={hintId}
        className="h-7 text-xs"
      />
      <span id={hintId} className="sr-only">
        Use the arrow keys to move through members, Home and End for the first and last, and Enter to
        select.
      </span>
      <div ref={resultsRef} className="flex flex-wrap items-center gap-1.5" aria-live="polite">
        {results.map((identity) => {
          const active = selectedIds.includes(identity.id);
          return (
            <Button
              key={identity.id}
              data-assignee-result
              size="sm"
              variant={active ? "primary" : "secondary"}
              aria-pressed={active}
              onClick={() => onToggle(identity.id)}
            >
              {identityName(identity)}
            </Button>
          );
        })}
        {matches.hasNextPage ? (
          <Button size="sm" variant="ghost" onClick={() => void matches.fetchNextPage()} disabled={matches.isFetchingNextPage}>
            {matches.isFetchingNextPage ? "Loading…" : "Load more"}
          </Button>
        ) : null}
        <AssigneeSearchStatus
          error={matches.isError}
          pending={matches.isPending}
          count={results.length}
          onRetry={() => void matches.refetch()}
        />
      </div>
    </div>
  );
}
