"use client";

import { useMemo } from "react";
import { useQuery } from "@tanstack/react-query";
import { getAgentUsage } from "@/lib/api/jobs";
import { jobKeys } from "@/lib/hooks/useJobs";
import type { AgentRunStats, LastRun } from "@/lib/hooks/useRunFailures";
import type { Agent } from "@/lib/types/agent";

/** How long a newly added agent wears the "New" badge (NEXT_PUBLIC_NEW_AGENT_DAYS). */
export const NEW_AGENT_DAYS = Number(process.env.NEXT_PUBLIC_NEW_AGENT_DAYS) || 14;

/** Added to the org within NEW_AGENT_DAYS. */
export function isNewAgent(agent: Pick<Agent, "created_at">, now = Date.now()): boolean {
  const t = Date.parse(agent.created_at ?? "");
  return Number.isFinite(t) && now - t < NEW_AGENT_DAYS * 86_400_000;
}

function lastRun(status: string, at: string): LastRun {
  const s = status === "completed" || status === "failed" ? status : ["pending", "running", "paused"].includes(status) ? "running" : "other";
  return { status: s, at };
}

/**
 * When the signed-in user last ran each agent, from the jobs table — every
 * launch, not just the board tasks and articles useRunFailures samples, which
 * is why 30 of 31 agents used to say "New — try it".
 */
export function useAgentUsage(): Map<string, LastRun> {
  const { data } = useQuery({ queryKey: [...jobKeys.all, "agents"], queryFn: () => getAgentUsage(), staleTime: 30_000 });
  return useMemo(() => {
    const m = new Map<string, LastRun>();
    for (const u of data ?? []) m.set(u.agent_id, lastRun(u.last_status, u.last_at));
    return m;
  }, [data]);
}

/** A card's stats: failures as before, the last run from whichever is newer. */
export function withLastUse(stats: AgentRunStats | undefined, used: LastRun | undefined): AgentRunStats | undefined {
  if (!used) return stats;
  const last = stats?.last && stats.last.at > used.at ? stats.last : used;
  return { failed: stats?.failed ?? 0, last };
}
