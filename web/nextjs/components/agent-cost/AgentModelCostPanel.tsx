"use client";

import Link from "next/link";
import { ArrowRight, Gauge } from "lucide-react";

import { UsageBar } from "@/components/ai/UsageMeter";
import { Skeleton } from "@/components/usage/shared";
import { creditsInWords } from "@/lib/agent-cost/format";
import type { AgentUsageStats } from "@/lib/api/agent-cost";
import { useAgentModels, useAgentRunCost, useAgentUsage, useCostInputs } from "@/lib/hooks/useAgentCost";
import { useUsage } from "@/lib/hooks/useModelAccess";
import { useUsageCurrency } from "@/lib/hooks/useUsage";
import { formatMoney, pick, type Currency } from "@/lib/money";
import { friendlyDateTime } from "@/lib/usage/format";
import { EstimateLine } from "./EstimateLine";
import { CurrencyToggle, Sparkline } from "./parts";
import { PoweredBy } from "./PoweredBy";
import { LiveRunCost, RunReceipt, usageHrefFor } from "./RunCost";

/**
 * Which AI models an agent runs on and what it costs, the same on every
 * agent's page: the models ("Powered by"), what the next run should cost,
 * the cost of the run in progress or the last one, and the viewer's own use
 * of the agent. Numbers come from the Usage tab's records, so they match it.
 */
export function AgentModelCostPanel({ agentId, agentName }: { agentId: string; agentName: string }) {
  const [currency, setCurrency] = useUsageCurrency();
  const models = useAgentModels(agentId);
  const values = useCostInputs((s) => s.values[agentId]);
  const launched = useCostInputs((s) => s.launched[agentId]);
  const run = useAgentRunCost(agentId, launched ?? "latest");
  const usage = useAgentUsage(agentId);
  const showMoney = models.data?.show_cost ?? true;
  const hasSteps = (models.data?.steps ?? []).some((s) => !s.off);

  return (
    <section aria-labelledby="agent-cost-title" className="rounded-lg border border-border bg-card p-4" data-testid="agent-cost-panel">
      <div className="flex flex-wrap items-start justify-between gap-3">
        <div className="min-w-0 flex-1 space-y-1">
          <h2 id="agent-cost-title" className="sr-only">
            Models and cost
          </h2>
          <PoweredBy data={models.data} loading={models.isLoading} currency={currency} />
        </div>
        {showMoney && hasSteps && <CurrencyToggle currency={currency} onChange={setCurrency} />}
      </div>

      {models.isError ? (
        <p className="mt-3 text-sm text-muted-foreground">Cost not available yet.</p>
      ) : hasSteps || usage.data?.runs ? (
        <div className="mt-4 grid gap-4 lg:grid-cols-[minmax(0,1fr)_minmax(0,22rem)]">
          <div className="space-y-3">
            <div className="rounded-lg bg-muted/40 px-3 py-2">
              <EstimateLine agentId={agentId} values={values ?? {}} />
              <p className="mt-0.5 text-2xs text-muted-foreground">
                For a run with {values ? "the inputs you've entered" : "the usual inputs"}.
              </p>
            </div>
            {run.isLoading ? (
              <Skeleton className="h-16 rounded-lg" />
            ) : run.data?.status === "running" ? (
              <LiveRunCost run={run.data} currency={currency} />
            ) : run.data ? (
              <RunReceipt run={run.data} currency={currency} agentName={agentName} />
            ) : null}
          </div>
          <UsageSummary stats={usage.data} loading={usage.isLoading} currency={currency} agentName={agentName} />
        </div>
      ) : null}
    </section>
  );
}

function Stat({ label, value }: { label: string; value: string }) {
  return (
    <div className="min-w-0">
      <dt className="truncate text-2xs text-muted-foreground">{label}</dt>
      <dd className="truncate text-sm font-semibold tabular-nums">{value}</dd>
    </div>
  );
}

/** "My usage of this agent": this month, the average run, the last run, 30 days at a glance. */
function UsageSummary({
  stats,
  loading,
  currency,
  agentName,
}: {
  stats: AgentUsageStats | undefined;
  loading: boolean;
  currency: Currency;
  agentName: string;
}) {
  const { data: meters } = useUsage();
  if (loading && !stats) return <Skeleton className="h-36 rounded-lg" />;
  if (!stats) return null;
  const money = (m: { usd: number | null; gbp: number | null } | null | undefined, credits?: number | null) => {
    const v = pick(m, currency);
    if (v != null) return formatMoney(v, currency);
    return creditsInWords(credits) ?? "—";
  };
  const points = dailyPoints(stats, currency);
  const top = meters && meters.length > 0
    ? [...meters].sort((a, b) => b.used / Math.max(1, b.limit) - a.used / Math.max(1, a.limit))[0]
    : null;
  return (
    <div className="space-y-3 rounded-lg border border-border p-3" data-testid="agent-usage-summary">
      <div className="flex items-center justify-between gap-2">
        <h3 className="text-sm font-semibold">My usage of this agent</h3>
        <Link href={usageHrefFor(agentName)} className="inline-flex items-center gap-0.5 text-xs font-medium text-primary hover:underline">
          See all usage <ArrowRight className="h-3 w-3" aria-hidden />
        </Link>
      </div>
      {stats.runs === 0 && stats.runs_this_month === 0 ? (
        <p className="text-sm text-muted-foreground">No runs yet. Your runs and what they cost will show here.</p>
      ) : (
        <>
          <dl className="grid grid-cols-2 gap-x-3 gap-y-2">
            <Stat label="Runs this month" value={stats.runs_this_month.toLocaleString("en-GB")} />
            <Stat label="Spent this month" value={money(stats.cost_this_month, stats.credits_this_month)} />
            <Stat label="Average per run" value={stats.runs > 0 ? money(stats.average_cost) : "—"} />
            <Stat label="Last run" value={stats.last_run_cost ? money(stats.last_run_cost) : "—"} />
          </dl>
          <div className="flex items-center justify-between gap-2">
            <span className="text-2xs text-muted-foreground">Cost per day, last 30 days</span>
            <Sparkline points={points} label={`Cost per day over the last 30 days, ${money(stats.cost_this_month)} this month`} />
          </div>
          {stats.last_run_at && <p className="text-2xs text-muted-foreground">Last run {friendlyDateTime(stats.last_run_at)}</p>}
        </>
      )}
      {top && (
        <div className="space-y-1 border-t border-border pt-2">
          <p className="flex items-center gap-1 text-2xs font-medium text-muted-foreground">
            <Gauge className="h-3 w-3" aria-hidden /> Plan allowance
          </p>
          <UsageBar meter={top} compact />
        </div>
      )}
    </div>
  );
}

/** 30 daily totals (zero on days without runs), oldest first. */
function dailyPoints(stats: AgentUsageStats, currency: Currency): number[] {
  const byDay = new Map(stats.daily.map((d) => [d.day, pick(d.cost, currency) ?? 0]));
  const out: number[] = [];
  const today = new Date();
  for (let i = 29; i >= 0; i--) {
    const d = new Date(today.getFullYear(), today.getMonth(), today.getDate() - i);
    const key = `${d.getFullYear()}-${String(d.getMonth() + 1).padStart(2, "0")}-${String(d.getDate()).padStart(2, "0")}`;
    out.push(byDay.get(key) ?? 0);
  }
  return out;
}
