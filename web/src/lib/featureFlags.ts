import type { ReactNode } from "react";
import { useQuery } from "@tanstack/react-query";
import { listFeatureFlags } from "./api";
import type { FeatureFlag } from "./api";

export const featureFlagsKey = ["feature-flags"] as const;

export function useFeatureFlags() {
  return useQuery({
    queryKey: featureFlagsKey,
    queryFn: ({ signal }) => listFeatureFlags(signal),
    staleTime: 60_000,
  });
}

export function resolveFeatureFlag(flags: FeatureFlag[] | undefined, key: string): FeatureFlag | undefined {
  return flags?.find((flag) => flag.key === key);
}

/**
 * Resolves one tenant flag. Unknown flags and flags hidden by rollout are
 * simply disabled; callers should render the disabled state as absent, not
 * broken.
 */
export function useFeatureFlag(key: string): { enabled: boolean; loading: boolean; flag?: FeatureFlag } {
  const query = useFeatureFlags();
  const flag = resolveFeatureFlag(query.data?.items, key);
  return { enabled: flag?.enabled ?? false, loading: query.isLoading, flag };
}

export interface FeatureGateProps {
  flag: string;
  children: ReactNode;
  fallback?: ReactNode;
}

/** Renders children only when the flag is enabled (and after flags load). */
export function FeatureGate({ flag, children, fallback = null }: FeatureGateProps) {
  const { enabled, loading } = useFeatureFlag(flag);
  if (loading) return null;
  return enabled ? children : fallback;
}
