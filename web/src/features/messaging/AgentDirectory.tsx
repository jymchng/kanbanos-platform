import type { AgentEndpoint } from "@/lib/api";
import { Badge, Button, EmptyState, ErrorState, SkeletonList } from "@/components/ui";
import { formatNumber, formatRelative, initialsOf } from "@/lib/format";
import type { ComposeTarget } from "./messagingHelpers";

export interface AgentDirectoryProps {
  endpoints: AgentEndpoint[];
  loading: boolean;
  error: unknown;
  onRetry: () => void;
  onMessage: (target: ComposeTarget) => void;
  onWithdraw: (endpoint: AgentEndpoint) => void;
  withdrawingId?: string | null;
  ownIdentityId?: string;
}

function errorText(error: unknown): string {
  if (error instanceof Error) return error.message;
  return error ? String(error) : "";
}

/** Live endpoints (agents and people who publish an address) in this tenant. */
export function AgentDirectory({
  endpoints,
  loading,
  error,
  onRetry,
  onMessage,
  onWithdraw,
  withdrawingId,
  ownIdentityId,
}: AgentDirectoryProps) {
  if (loading) {
    return (
      <div className="p-3" aria-busy="true" aria-label="Loading agents">
        <SkeletonList rows={4} />
      </div>
    );
  }
  if (error) {
    return (
      <div className="p-3">
        <ErrorState title="Could not load agents" description={errorText(error)} onRetry={onRetry} retryLabel="Retry" />
      </div>
    );
  }
  if (endpoints.length === 0) {
    return (
      <div className="p-3">
        <EmptyState
          title="No agents online"
          description="An agent appears here while its endpoint lease is live. Leases last 60 seconds by default and are renewed by the agent."
        />
      </div>
    );
  }

  return (
    <ul role="list" aria-label="Agents online" className="divide-y divide-slate-800">
      {endpoints.map((endpoint) => {
        const own = ownIdentityId && endpoint.identity_id === ownIdentityId;
        const target: ComposeTarget = {
          key: `identity:${endpoint.identity_id}`,
          group: "Agents",
          target: { identity_id: endpoint.identity_id },
          peerKey: `agent:${endpoint.identity_id}`,
          peerId: endpoint.identity_id,
          title: endpoint.display_name || endpoint.username,
          username: endpoint.username,
          identityType: endpoint.identity_type,
        };
        return (
          <li key={endpoint.id} className="px-3 py-2.5">
            <div className="flex items-start gap-2.5">
              <span
                aria-hidden
                className="mt-0.5 flex h-7 w-7 shrink-0 items-center justify-center rounded-sm border border-blue-700 bg-blue-950 font-mono text-[10px] font-bold text-blue-300"
              >
                {initialsOf(endpoint.display_name || endpoint.username)}
              </span>
              <div className="min-w-0 flex-1">
                <div className="flex flex-wrap items-baseline gap-x-2 gap-y-0.5">
                  <span className="truncate text-[13px] font-semibold text-slate-100">
                    {endpoint.display_name || endpoint.username}
                  </span>
                  <span className="font-mono text-[10px] text-slate-500">@{endpoint.username}</span>
                  {own ? <Badge variant="indigo">you</Badge> : null}
                </div>
                <p className="mt-0.5 font-mono text-[10px] uppercase tracking-wide text-slate-500">
                  {endpoint.host_id}
                  {endpoint.session_label ? ` · ${endpoint.session_label}` : ""} · lease {formatRelative(endpoint.expires_at)}
                </p>
                <div className="mt-1 flex flex-wrap items-center gap-1">
                  <Badge variant={endpoint.kind === "uds" ? "green" : "blue"}>{endpoint.kind}</Badge>
                  <Badge variant="slate">{endpoint.identity_type}</Badge>
                  {endpoint.capabilities.slice(0, 3).map((capability) => (
                    <Badge key={capability} variant="default">
                      {capability}
                    </Badge>
                  ))}
                  {endpoint.capabilities.length > 3 ? (
                    <span className="font-mono text-[10px] text-slate-500">+{formatNumber(endpoint.capabilities.length - 3)}</span>
                  ) : null}
                </div>
                <div className="mt-1.5 flex items-center gap-2">
                  <Button size="sm" variant="outline" onClick={() => onMessage(target)}>
                    Message
                  </Button>
                  {own ? (
                    <Button
                      size="sm"
                      variant="destructive"
                      disabled={withdrawingId === endpoint.id}
                      onClick={() => onWithdraw(endpoint)}
                    >
                      {withdrawingId === endpoint.id ? "Withdrawing…" : "Withdraw"}
                    </Button>
                  ) : null}
                </div>
              </div>
            </div>
          </li>
        );
      })}
    </ul>
  );
}
