import { inWorkspace } from "./membershipScope";
import { useLacksPermission } from "./useLacksPermission";

/**
 * Whether to offer creating boards in the given workspace. The server requires
 * "configure" from a role whose membership is tenant-wide or inside this
 * workspace. False while loading; when that cannot be found out, true: the
 * server decides.
 */
export function useCanCreateBoard(workspaceId: string | null): { canCreate: boolean; loading: boolean } {
  const { lacks, loading } = useLacksPermission("configure", "board", (m) => inWorkspace(m, workspaceId));
  return { canCreate: !loading && !lacks, loading };
}
