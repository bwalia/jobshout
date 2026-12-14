"use client";

import type { ReactNode } from "react";
import {
  Activity,
  Bot,
  Clapperboard,
  Cpu,
  Gauge,
  Info,
  ListChecks,
  PoundSterling,
  DollarSign,
  type LucideIcon,
} from "lucide-react";
import { UsageBar } from "@/components/ai/UsageMeter";
import { useUsage } from "@/lib/hooks/useModelAccess";
import type { UsageSummary } from "@/lib/api/usage";
import { formatPick, pick, type Currency } from "@/lib/money";
import { formatResetDate } from "@/lib/strings/ai";
import { compactNumber, modelLabel, percentChange } from "@/lib/usage/format";
import { cn } from "@/lib/utils/cn";
import { Skeleton } from "./shared";

function Change({ current, previous, lowerIsBetter = false }: { current: number; previous?: number | null; lowerIsBetter?: boolean }) {
  const pct = percentChange(current, previous);
  if (pct === null) {
    return <span className="text-xs text-muted-foreground">No earlier data to compare</span>;
  }
  const rounded = Math.round(pct);
  if (rounded === 0) return <span className="text-xs text-muted-foreground">Same as previous period</span>;
  const up = rounded > 0;
  const good = lowerIsBetter ? !up : up;
  return (
    <span
      className={cn(
        "inline-flex items-center gap-0.5 text-xs font-medium",
        good ? "text-emerald-700 dark:text-emerald-400" : "text-amber-800 dark:text-amber-300"
      )}
    >
      <span>
        {up ? "↑" : "↓"} {Math.abs(rounded)}% vs previous period
      </span>
    </span>
  );
}

function StatCard({
  icon: Icon,
  title,
  value,
  footer,
  testId,
}: {
  icon: LucideIcon;
  title: string;
  value: ReactNode;
  footer?: ReactNode;
  testId?: string;
}) {
  return (
    <div className="flex flex-col gap-2 rounded-xl border border-border bg-card p-4" data-testid={testId}>
      <div className="flex items-center gap-2 text-sm font-medium text-muted-foreground">
        <span className="flex h-8 w-8 items-center justify-center rounded-lg bg-accent text-accent-foreground">
          <Icon className="h-4 w-4" aria-hidden />
        </span>
        {title}
      </div>
      <div className="tabular-nums text-3xl font-semibold leading-tight text-foreground">{value}</div>
      {footer && <div className="min-h-[1rem]">{footer}</div>}
    </div>
  );
}

function AllowanceCard() {
  const { data: meters, isLoading } = useUsage();
  if (isLoading) return <Skeleton className="h-[132px] rounded-xl" />;
  if (!meters || meters.length === 0) {
    return (
      <StatCard
        icon={Gauge}
        title="Plan allowance"
        value={<span className="text-xl">No monthly limits</span>}
        footer={<span className="text-xs text-muted-foreground">Your plan has no capped models.</span>}
        testId="usage-card-allowance"
      />
    );
  }
  // The allowance closest to running out.
  const top = [...meters].sort((a, b) => b.used / Math.max(1, b.limit) - a.used / Math.max(1, a.limit))[0];
  const remaining = Math.max(0, top.limit - top.used);
  return (
    <div className="flex flex-col gap-2 rounded-xl border border-border bg-card p-4" data-testid="usage-card-allowance">
      <div className="flex items-center gap-2 text-sm font-medium text-muted-foreground">
        <span className="flex h-8 w-8 items-center justify-center rounded-lg bg-accent text-accent-foreground">
          <Gauge className="h-4 w-4" aria-hidden />
        </span>
        Plan allowance
      </div>
      <div className="tabular-nums text-xl font-semibold">
        {top.used.toLocaleString("en-GB")} used · {remaining.toLocaleString("en-GB")} left
      </div>
      <UsageBar meter={top} compact />
      <p className="text-xs text-muted-foreground">
        {meters.length > 1 ? `Closest of ${meters.length} allowances. ` : ""}
        Plan resets on {formatResetDate(top.reset_at)}
      </p>
    </div>
  );
}

export function SummaryCards({
  summary,
  loading,
  currency,
  showCost,
}: {
  summary?: UsageSummary;
  loading: boolean;
  currency: Currency;
  showCost: boolean;
}) {
  if (loading && !summary) {
    return (
      <div className="grid gap-4 sm:grid-cols-2 xl:grid-cols-4" aria-busy="true" aria-label="Loading summary">
        {Array.from({ length: 8 }).map((_, i) => (
          <Skeleton key={i} className="h-[132px] rounded-xl" />
        ))}
      </div>
    );
  }
  const s = summary;
  const prev = s?.previous;
  const costNow = pick(s?.ai_cost, currency) ?? 0;
  const costPrev = pick(prev?.ai_cost, currency);
  const used = s?.most_used_model;
  const costly = s?.most_expensive_model;

  return (
    <div className="grid gap-4 sm:grid-cols-2 xl:grid-cols-4">
      <StatCard
        icon={Activity}
        title="Total actions"
        value={compactNumber(s?.total_actions ?? 0)}
        footer={<Change current={s?.total_actions ?? 0} previous={prev?.total_actions} />}
        testId="usage-card-actions"
      />
      <StatCard
        icon={Clapperboard}
        title="Videos generated"
        value={compactNumber(s?.videos_generated ?? 0)}
        footer={<Change current={s?.videos_generated ?? 0} previous={prev?.videos_generated} />}
        testId="usage-card-videos"
      />
      <StatCard
        icon={Bot}
        title="Jobs started"
        value={compactNumber(s?.agent_runs ?? 0)}
        footer={<Change current={s?.agent_runs ?? 0} previous={prev?.agent_runs} />}
        testId="usage-card-agent-runs"
      />
      <StatCard
        icon={ListChecks}
        title="Jobs finished"
        value={compactNumber(s?.tasks_run ?? 0)}
        footer={<Change current={s?.tasks_run ?? 0} previous={prev?.tasks_run} />}
        testId="usage-card-tasks"
      />
      {showCost ? (
        <StatCard
          icon={currency === "GBP" ? PoundSterling : DollarSign}
          title="Total AI cost"
          value={<span data-testid="usage-total-cost">{formatPick(s?.ai_cost, currency)}</span>}
          footer={
            <div className="flex flex-col gap-0.5">
              <Change current={costNow} previous={costPrev} lowerIsBetter />
              {(s?.unpriced_calls ?? 0) > 0 && (
                <span className="group relative inline-flex items-center gap-1 text-xs text-muted-foreground">
                  {s?.unpriced_calls} call{s?.unpriced_calls === 1 ? "" : "s"} without a price not included
                  <button
                    type="button"
                    aria-describedby="unpriced-calls-tip"
                    aria-label="Why aren't these calls priced?"
                    className="rounded-full text-muted-foreground hover:text-foreground focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring"
                  >
                    <Info className="h-3.5 w-3.5" aria-hidden />
                  </button>
                  <span
                    id="unpriced-calls-tip"
                    role="tooltip"
                    className="pointer-events-none invisible absolute bottom-full left-0 z-20 mb-1 w-64 rounded-md border border-border bg-popover p-2 text-xs text-popover-foreground opacity-0 shadow-md transition-opacity group-focus-within:visible group-focus-within:opacity-100 group-hover:visible group-hover:opacity-100"
                  >
                    These AI calls used a model with no price on file, such as a self-hosted model or one added
                    without rates. They count towards calls and tokens, but not towards cost, so the real total may
                    be higher.
                  </span>
                </span>
              )}
            </div>
          }
          testId="usage-card-cost"
        />
      ) : (
        <StatCard
          icon={Cpu}
          title="AI calls"
          value={compactNumber(s?.ai_calls ?? 0)}
          footer={<span className="text-xs text-muted-foreground">Model calls made for you</span>}
          testId="usage-card-ai-calls"
        />
      )}
      <StatCard
        icon={Cpu}
        title="Most used model"
        value={<span className="text-xl">{used ? modelLabel(used.model, used.provider) : "—"}</span>}
        footer={
          <span className="text-xs text-muted-foreground">
            {used ? `${used.calls.toLocaleString("en-GB")} calls` : "No AI calls yet"}
          </span>
        }
        testId="usage-card-most-used"
      />
      {showCost && (
        <StatCard
          icon={Cpu}
          title="Most expensive model"
          value={<span className="text-xl">{costly ? modelLabel(costly.model, costly.provider) : "—"}</span>}
          footer={
            <span className="text-xs text-muted-foreground">
              {costly ? `${formatPick(costly.cost, currency)} across ${costly.calls.toLocaleString("en-GB")} calls` : "No paid AI calls yet"}
            </span>
          }
          testId="usage-card-most-expensive"
        />
      )}
      <AllowanceCard />
    </div>
  );
}
