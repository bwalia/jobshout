"use client";

import type { NavBadge } from "@/lib/nav";
import { useJobsSummary } from "@/lib/hooks/useJobs";
import { useRunFailures } from "@/lib/hooks/useRunFailures";

/** Counts for sidebar items, keyed by NavItem.badge. */
export function useNavBadges(): Partial<Record<NavBadge, number>> {
  const { failedTaskIds, failedAgentCount } = useRunFailures();
  const { data: jobs } = useJobsSummary();
  return {
    "failed-tasks": failedTaskIds.size,
    "failed-agents": failedAgentCount,
    "running-tasks": jobs?.running ?? 0,
  };
}
