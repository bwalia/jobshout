"use client";

import { useQuery } from "@tanstack/react-query";
import type { NavBadge, NavCount } from "@/lib/nav";
import { getDashboardSummary } from "@/lib/api/metrics";
import { listJobs } from "@/lib/api/jobs";
import { jobKeys, useJobsSummary } from "@/lib/hooks/useJobs";
import { useRunFailures } from "@/lib/hooks/useRunFailures";
import { useAuthStore } from "@/lib/store/auth-store";

/** The dashboard summary: shared with Home, so one request serves both. */
export function useDashboardSummary() {
  return useQuery({ queryKey: ["metrics", "summary"], queryFn: getDashboardSummary });
}

/**
 * How many runs failed, in the Runs page's scope (the org's for an admin,
 * else your own): the total its "Show failures only" view lists.
 */
export function useFailedRunCount(): number | undefined {
  const role = useAuthStore((s) => s.user?.role);
  const scope = role === "admin" || role === "owner" ? ("all" as const) : ("" as const);
  const filters = { status: "failed" as const, limit: 1, scope };
  const { data } = useQuery({
    queryKey: [...jobKeys.lists(), "nav-failed", filters],
    queryFn: () => listJobs(filters),
    refetchInterval: 30_000,
    refetchIntervalInBackground: false,
  });
  return data?.total;
}

/**
 * Sidebar numbers: red failure counts (keyed by NavItem.badge) and plain
 * counts (keyed by NavItem.count). A failure count wins when above zero.
 */
export function useNavBadges(): {
  badges: Partial<Record<NavBadge, number>>;
  counts: Partial<Record<NavCount, number>>;
} {
  const { failedAgentCount } = useRunFailures();
  const { data: summary } = useDashboardSummary();
  // Same query as the job toasts and the same scope (your own jobs) as the
  // Jobs page. "Running" counts running and queued (pending) jobs.
  const { data: jobs } = useJobsSummary();
  const failedRuns = useFailedRunCount();
  return {
    badges: {
      "failed-runs": failedRuns,
      "failed-agents": failedAgentCount,
    },
    counts: {
      "jobs-running": jobs?.running,
      "agents-total": summary?.total_agents,
    },
  };
}
