"use client";

import { useMemo } from "react";
import Link from "next/link";
import { ArrowRight } from "lucide-react";
import { agentHref } from "@/lib/agents/links";
import { NeedsAttention } from "@/components/dashboard/NeedsAttention";
import { AskAiCard } from "@/components/ai/AskAiCard";
import { useRunFailures } from "@/lib/hooks/useRunFailures";
import { useDashboardSummary } from "@/lib/hooks/useNavBadges";
import { useJobsSummary } from "@/lib/hooks/useJobs";
import { useAgents } from "@/lib/hooks/useAgents";
import { useAllTasks, useTasks } from "@/lib/hooks/useTasks";
import { useAuthStore } from "@/lib/store/auth-store";
import { SecurityTesterCard } from "@/components/dashboard/SecurityTesterCard";
import { HomeCard, Skeleton, initials } from "@/components/dashboard/HomeCard";
import { HomeGreeting } from "@/components/dashboard/HomeGreeting";
import { HomeStatCards } from "@/components/dashboard/HomeStatCards";
import { LiveActivity } from "@/components/dashboard/LiveActivity";
import { StatusStackedBar } from "@/components/dashboard/StatusStackedBar";
import type { Agent } from "@/lib/types/agent";
import type { Task } from "@/lib/types/project";

const cardLink =
  "inline-flex min-h-10 items-center gap-1 text-sm font-medium text-primary hover:underline";

// The Task throughput chart moved to the Runs page (components/dashboard/ThroughputCard).
export function DashboardPanel() {
  const user = useAuthStore((s) => s.user);

  const summaryQuery = useDashboardSummary();
  const jobsQuery = useJobsSummary();
  const jobCounts = jobsQuery.data?.counts;
  const { data: agentsResp, isLoading: agentsLoading } = useAgents({
    per_page: 100,
  });
  const { data: tasksResp, isLoading: tasksLoading } = useTasks({
    per_page: 20,
  });

  const summary = summaryQuery.data;
  const tasks = useMemo(() => tasksResp?.data ?? [], [tasksResp]);
  const agents = useMemo(() => agentsResp?.data ?? [], [agentsResp]);
  const agentNames = useMemo(() => new Map(agents.map((a) => [a.id, a.name])), [agents]);

  const recentTasks: Task[] = useMemo(
    () =>
      [...tasks]
        .sort(
          (a, b) =>
            new Date(b.updated_at).getTime() - new Date(a.updated_at).getTime()
        )
        .slice(0, 7),
    [tasks]
  );

  // Per-agent task counts. The stored performance_score is never computed,
  // so it showed 0% for agents that had finished plenty of work.
  const { data: allTasksResp } = useAllTasks();
  const agentTasks = useMemo(() => {
    const m = new Map<string, { done: number; open: number }>();
    for (const t of allTasksResp?.data ?? []) {
      if (!t.assigned_agent_id) continue;
      const c = m.get(t.assigned_agent_id) ?? { done: 0, open: 0 };
      if (t.status === "done") c.done += 1;
      else c.open += 1;
      m.set(t.assigned_agent_id, c);
    }
    return m;
  }, [allTasksResp]);
  const countsFor = (id: string) => agentTasks.get(id) ?? { done: 0, open: 0 };

  const topAgents: Agent[] = useMemo(
    () =>
      [...agents]
        .sort((a, b) => {
          const ca = agentTasks.get(a.id), cb = agentTasks.get(b.id);
          return (cb ? cb.done + cb.open : 0) - (ca ? ca.done + ca.open : 0);
        })
        .slice(0, 6),
    [agents, agentTasks]
  );

  const { byAgent } = useRunFailures();
  const failedRuns = (agentId: string) => byAgent.get(agentId)?.failed ?? 0;

  // "Working" = the agent's latest run (task, article or course) is running.
  const working = useMemo(
    () => Array.from(byAgent.values()).filter((s) => s.last?.status === "running").length,
    [byAgent]
  );
  const totalAgents = summary?.total_agents;
  const firstName = user?.full_name?.split(" ")[0];

  return (
    <div className="mx-auto max-w-7xl space-y-6 p-4 sm:p-6">
      <HomeGreeting
        firstName={firstName}
        working={totalAgents !== undefined ? working : undefined}
        idle={totalAgents !== undefined ? Math.max(0, totalAgents - working) : undefined}
        running={jobsQuery.data?.running}
        completed={jobCounts?.completed}
      />

      <AskAiCard />

      <NeedsAttention />

      <HomeStatCards
        summary={summary}
        jobs={jobCounts}
        loading={summaryQuery.isLoading || jobsQuery.isLoading}
        working={working}
      />

      <div className="grid gap-4 lg:grid-cols-3">
        <HomeCard
          title="Live activity"
          className="lg:col-span-2"
          action={
            <Link href="/panel/runs" className={cardLink}>
              All runs <ArrowRight className="h-3.5 w-3.5" aria-hidden />
            </Link>
          }
        >
          <LiveActivity tasks={recentTasks} agentNames={agentNames} loading={tasksLoading} />
        </HomeCard>

        <HomeCard title="Project tasks by status">
          {summaryQuery.isLoading ? (
            <Skeleton className="h-[200px]" />
          ) : (
            <StatusStackedBar counts={summary?.tasks_by_status ?? {}} />
          )}
        </HomeCard>
      </div>

      <div className="grid gap-4 lg:grid-cols-3">
        <HomeCard
          title="Your agents"
          action={
            <Link
              href="/panel/agents"
              className={cardLink}
            >
              All agents <ArrowRight className="h-3.5 w-3.5" aria-hidden />
            </Link>
          }
        >
          {agentsLoading ? (
            <div className="space-y-3">
              {Array.from({ length: 5 }).map((_, i) => (
                <Skeleton key={i} className="h-10" />
              ))}
            </div>
          ) : topAgents.length === 0 ? (
            <div className="flex h-40 flex-col items-center justify-center gap-2 text-center">
              <p className="text-sm text-muted-foreground">No agents yet.</p>
              <Link
                href="/panel/agents?new=1"
                className="text-sm font-medium text-primary hover:underline"
              >
                Create your first agent
              </Link>
            </div>
          ) : (
            <ul className="space-y-4">
              {topAgents.map((agent) => (
                <li key={agent.id}>
                  <Link
                    href={agentHref(agent.id)}
                    className="group flex items-center gap-3"
                  >
                    <span
                      aria-hidden
                      className="flex h-9 w-9 shrink-0 items-center justify-center rounded-full bg-primary-tint font-display text-xs font-bold text-primary"
                    >
                      {initials(agent.name)}
                    </span>
                    <div className="min-w-0 flex-1">
                      <p className="truncate text-sm font-medium group-hover:text-primary">
                        {agent.name}
                      </p>
                      <p className="mt-0.5 text-xs text-muted-foreground">
                        {countsFor(agent.id).done} done
                        {countsFor(agent.id).open > 0 && ` · ${countsFor(agent.id).open} to do`}
                        {failedRuns(agent.id) > 0 && (
                          <span className="font-medium text-destructive">
                            {" "}· {failedRuns(agent.id)} failed run{failedRuns(agent.id) === 1 ? "" : "s"}
                          </span>
                        )}
                      </p>
                    </div>
                  </Link>
                </li>
              ))}
            </ul>
          )}
        </HomeCard>

        <SecurityTesterCard />
      </div>
    </div>
  );
}
