import Link from "next/link";
import { Activity, Bot, CheckCircle2, ListChecks } from "lucide-react";
import type { DashboardSummary } from "@/lib/api/metrics";
import type { JobCounts } from "@/lib/types/job";
import { boardHref } from "@/lib/run-links";
import { cn } from "@/lib/utils/cn";
import { Skeleton } from "./HomeCard";

function StatCard({
  label,
  value,
  hint,
  icon: Icon,
  iconCls,
  bar,
  barCls,
  href,
}: {
  label: string;
  value: React.ReactNode;
  hint: string;
  icon: React.ElementType;
  iconCls: string;
  /** 0–100 */
  bar: number;
  barCls: string;
  href: string;
}) {
  return (
    <Link
      href={href}
      className="group flex flex-col rounded-card border border-border bg-card p-4 shadow-card transition-shadow hover:shadow-card-hover sm:p-5"
    >
      <div className="flex items-start justify-between gap-2">
        <p className="text-sm font-medium text-muted-foreground">{label}</p>
        <span className={cn("hidden h-8 w-8 items-center justify-center rounded-lg sm:flex", iconCls)}>
          <Icon className="h-4 w-4" aria-hidden />
        </span>
      </div>
      <p className="mt-1 font-display text-[1.75rem] font-semibold leading-tight tracking-[-0.02em] tabular-nums sm:text-[2rem]">
        {value}
      </p>
      <p className="mt-0.5 text-xs text-muted-foreground">{hint}</p>
      <div aria-hidden className="mt-3 h-1 overflow-hidden rounded-full bg-secondary">
        <div
          className={cn("h-full rounded-full transition-all duration-500", barCls)}
          style={{ width: `${Math.min(100, Math.max(0, bar))}%` }}
        />
      </div>
    </Link>
  );
}

const pct = (n: number, d: number) => (d > 0 ? Math.round((n / d) * 100) : 0);

/**
 * Four numbers, two per row on phones. Each counts exactly what the page it
 * links to lists: jobs (the jobs table, your own) link to Jobs; project tasks
 * (the board's tasks table) link to the board under Projects.
 */
export function HomeStatCards({
  summary,
  jobs,
  loading,
  working,
}: {
  summary?: DashboardSummary;
  jobs?: JobCounts;
  loading: boolean;
  /** Agents with a run going right now. */
  working: number;
}) {
  if (loading) {
    return (
      <div className="grid grid-cols-2 gap-3 sm:gap-4 xl:grid-cols-4">
        {Array.from({ length: 4 }).map((_, i) => (
          <Skeleton key={i} className="h-[136px] rounded-card" />
        ))}
      </div>
    );
  }
  const allJobs = jobs?.all ?? 0;
  const completed = jobs?.completed ?? 0;
  const running = (jobs?.running ?? 0) + (jobs?.pending ?? 0);
  const finished = completed + (jobs?.failed ?? 0) + (jobs?.stopped ?? 0);
  const total = summary?.total_tasks ?? 0;
  const done = summary?.tasks_completed ?? 0;
  const inProgress = summary?.tasks_in_progress ?? 0;
  const agents = summary?.total_agents ?? 0;
  const projects = summary?.total_projects ?? 0;

  return (
    <div className="grid grid-cols-2 gap-3 sm:gap-4 xl:grid-cols-4">
      <StatCard
        label="Jobs"
        value={allJobs.toLocaleString()}
        hint={`${running.toLocaleString()} running now`}
        href="/panel/tasks"
        icon={Activity}
        iconCls="bg-progress-pill text-progress-pill-foreground"
        bar={pct(running, allJobs)}
        barCls="bg-progress"
      />
      <StatCard
        label="Jobs completed"
        value={completed.toLocaleString()}
        hint={`${pct(completed, finished)}% of finished jobs`}
        href="/panel/tasks?status=completed"
        icon={CheckCircle2}
        iconCls="bg-done-pill text-done-pill-foreground"
        bar={pct(completed, finished)}
        barCls="bg-done"
      />
      <StatCard
        label="Project tasks"
        value={total.toLocaleString()}
        hint={`${done.toLocaleString()} done · ${inProgress.toLocaleString()} in progress · ${projects} project${projects === 1 ? "" : "s"}`}
        href={boardHref()}
        icon={ListChecks}
        iconCls="bg-primary-tint text-primary"
        bar={pct(done, total)}
        barCls="bg-primary"
      />
      <StatCard
        label="Agents working"
        value={
          <>
            {working}
            <span className="text-lg font-medium text-muted-foreground"> / {agents}</span>
          </>
        }
        hint={`${Math.max(0, agents - working)} idle`}
        href="/panel/agents"
        icon={Bot}
        iconCls="bg-secondary text-foreground"
        bar={pct(working, agents)}
        barCls="bg-primary"
      />
    </div>
  );
}
