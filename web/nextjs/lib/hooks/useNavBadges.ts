"use client";

import { useQuery } from "@tanstack/react-query";
import type { NavBadge, NavCount } from "@/lib/nav";
import { getDashboardSummary } from "@/lib/api/metrics";
import { getOrgTaskRuns } from "@/lib/api/task-runs";
import { taskRunKeys } from "@/lib/hooks/useTaskRuns";
import { useRunFailures } from "@/lib/hooks/useRunFailures";

const RUNNING = { status: "running", per_page: 1 } as const;

/** The dashboard summary: shared with Home, so one request serves both. */
export function useDashboardSummary() {
  return useQuery({ queryKey: ["metrics", "summary"], queryFn: getDashboardSummary });
}

/** How many task runs are running right now. Refreshes every 15s. */
export function useRunningRunCount(): number | undefined {
  const { data } = useQuery({
    queryKey: taskRunKeys.org(RUNNING),
    queryFn: () => getOrgTaskRuns(RUNNING),
    refetchInterval: 15_000,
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
  const { failedTaskIds, failedAgentCount } = useRunFailures();
  const { data: summary } = useDashboardSummary();
  const running = useRunningRunCount();
  return {
    badges: {
      "failed-tasks": failedTaskIds.size,
      "failed-agents": failedAgentCount,
    },
    counts: {
      "tasks-total": summary?.total_tasks,
      "runs-running": running,
      "agents-total": summary?.total_agents,
    },
  };
}
