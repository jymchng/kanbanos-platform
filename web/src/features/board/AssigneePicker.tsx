import { useEffect, useMemo, useState } from "react";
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
export function AssigneePicker({ open, selectedIds, onToggle }: AssigneePickerProps) {
  const [term, setTerm] = useState("");
  const [search, setSearch] = useState("");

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
    queryKey: ["assignee-search", search],
    queryFn: ({ pageParam, signal }) =>
      searchIdentities({ q: search || undefined, limit: PAGE_SIZE, cursor: pageParam ?? undefined }, signal),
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

  if (!open) return null;

  return (
    <div className="mt-1 w-full space-y-1.5">
      <Input
        value={term}
        onChange={(event) => setTerm(event.target.value)}
        placeholder="Search all members…"
        aria-label="Search assignees"
        className="h-7 text-xs"
      />
      <div className="flex flex-wrap items-center gap-1.5" aria-live="polite">
        {results.map((identity) => {
          const active = selectedIds.includes(identity.id);
          return (
            <Button
              key={identity.id}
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
