import { useQuery } from "@tanstack/react-query";
import { Link } from "react-router-dom";
import { getFailedSteps, getMe, listRoles } from "@/lib/api";
import { formatNumber } from "@/lib/format";
import { grants } from "@/features/board/membershipScope";

/** What the worker could not do, asked for only by tenant administrators. */
export function useFailedSteps() {
  const me = useQuery({ queryKey: ["me"], queryFn: ({ signal }) => getMe(signal), staleTime: 60_000 });
  const roles = useQuery({ queryKey: ["roles"], queryFn: ({ signal }) => listRoles(signal), staleTime: 60_000 });
  const tenantWide = me.data?.memberships?.filter((m) => m.resource_type === "tenant");
  return useQuery({
    queryKey: ["failed-steps"],
    queryFn: ({ signal }) => getFailedSteps(signal),
    enabled: !!tenantWide && !!roles.data && grants(tenantWide, roles.data, "configure"),
    staleTime: 60_000,
    refetchInterval: 5 * 60_000,
    retry: false,
  });
}

/**
 * Tells tenant administrators on every page that rules, notifications or
 * webhooks did not run and will not without them. What is still being tried
 * again is only listed in the settings.
 */
export function FailedStepsNotice({ workspaceId }: { workspaceId: string | null }) {
  const { data } = useFailedSteps();
  const missing = (data?.missing_schema.length ?? 0) > 0;
  const lost = data?.failures.reduce((sum, f) => sum + f.given_up, 0) ?? 0;
  if (!missing && lost === 0) return null;
  return (
    <div
      role="status"
      className="flex shrink-0 flex-wrap items-center gap-x-2 border-b border-red-800/60 bg-red-950/50 px-3 py-1.5 text-xs text-red-200 md:px-4"
    >
      <span>
        {missing
          ? "The database is not up to date, so parts of KanbanOS do not work."
          : `${formatNumber(lost)} ${lost === 1 ? "rule, notification or webhook" : "rules, notifications or webhooks"} did not run.`}
      </span>
      {workspaceId ? (
        <Link to={`/workspaces/${workspaceId}/settings#failed-steps`} className="font-medium underline">
          See what failed
        </Link>
      ) : null}
    </div>
  );
}
