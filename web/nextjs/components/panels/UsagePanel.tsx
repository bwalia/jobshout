"use client";

import { useMemo, useRef, useState, type KeyboardEvent } from "react";
import Link from "next/link";
import { useSearchParams } from "next/navigation";
import { Clapperboard, X } from "lucide-react";
import { ActivityTab } from "@/components/usage/ActivityTab";
import { AdminSection } from "@/components/usage/AdminSection";
import { DateRangePicker } from "@/components/usage/DateRangePicker";
import { BudgetsSection, FailuresSection } from "@/components/usage/LegacySections";
import { ModelsTab } from "@/components/usage/ModelsTab";
import { CostByModel, CostOverTime, UsageByFeature, UsageOverTime } from "@/components/usage/OverviewTab";
import { EmptyState } from "@/components/usage/shared";
import { SummaryCards } from "@/components/usage/SummaryCards";
import { agentHref } from "@/lib/agents/links";
import type { UsageQuery, UsageScope } from "@/lib/api/usage";
import { useAgents } from "@/lib/hooks/useAgents";
import {
  useUsageChart,
  useUsageContext,
  useUsageCosts,
  useUsageCurrency,
  useUsageModels,
  useUsageReportSummary,
} from "@/lib/hooks/useUsage";
import type { Currency } from "@/lib/money";
import { groupByFor, localTimeZone, rangeFromPreset, rangeToQuery, type DateRange } from "@/lib/usage/format";
import { cn } from "@/lib/utils/cn";

type Tab = "overview" | "activity" | "models";

const TABS: { id: Tab; label: string }[] = [
  { id: "overview", label: "Overview" },
  { id: "activity", label: "Activity" },
  { id: "models", label: "AI Models & Costs" },
];

function CurrencyToggle({ value, onChange }: { value: Currency; onChange: (c: Currency) => void }) {
  return (
    <div role="radiogroup" aria-label="Currency" className="flex rounded-lg border border-border bg-card p-1">
      {(["GBP", "USD"] as const).map((c) => (
        <button
          key={c}
          type="button"
          role="radio"
          aria-checked={value === c}
          onClick={() => onChange(c)}
          className={cn(
            "rounded-md px-3 py-1.5 text-sm font-semibold focus:outline-none focus-visible:ring-2 focus-visible:ring-ring",
            value === c ? "bg-primary text-primary-foreground" : "text-muted-foreground hover:text-foreground"
          )}
        >
          {c === "GBP" ? "£ GBP" : "$ USD"}
        </button>
      ))}
    </div>
  );
}

/**
 * Usage: everything the user did, which AI models it used and what they cost.
 */
export function UsagePanel() {
  const ctx = useUsageContext();
  const [range, setRange] = useState<DateRange>(() => rangeFromPreset("30d"));
  const [scopeChoice, setScopeChoice] = useState<UsageScope | null>(null);
  const [user, setUser] = useState<{ id: string; name: string } | null>(null);
  // An agent's page links here as ?tab=activity&agent=<name>.
  const params = useSearchParams();
  const linkedAgent = params?.get("agent") ?? "";
  const [tab, setTab] = useState<Tab>(() => (params?.get("tab") === "activity" || linkedAgent ? "activity" : "overview"));
  const [currency, setCurrency] = useUsageCurrency();
  const tabRefs = useRef<Record<Tab, HTMLButtonElement | null>>({ overview: null, activity: null, models: null });

  const isAdmin = !!ctx.data?.is_admin || !!ctx.data?.is_platform_admin;
  const scope: UsageScope = scopeChoice ?? ctx.data?.default_scope ?? "me";
  // Admins always see costs; others when the platform allows it.
  const showCost = isAdmin || (ctx.data?.show_cost ?? true);

  const { from, to } = rangeToQuery(range);
  const query: UsageQuery = useMemo(
    () => ({ from, to, scope, tz: localTimeZone(), user_id: user?.id }),
    [from, to, scope, user]
  );
  const groupBy = groupByFor(from, to);
  const ready = !ctx.isLoading;

  const summary = useUsageReportSummary(query, ready);
  const chart = useUsageChart({ ...query, groupBy }, ready && tab === "overview");
  const costs = useUsageCosts({ ...query, groupBy }, ready && tab === "overview" && showCost);
  const models = useUsageModels(query, ready && tab === "overview" && showCost);

  // The empty state's button opens the Video Producer when the org has it.
  const { data: agentsResp } = useAgents({ per_page: 100 });
  const videoHref = useMemo(() => {
    const agent = (agentsResp?.data ?? []).find((a) => a.metadata?.builtin === "video_producer");
    return agent ? agentHref(agent.id, "workspace") : "/panel/agents";
  }, [agentsResp]);
  const emptyAction = { href: videoHref, label: "Open the Video Producer" };

  const onTabKey = (e: KeyboardEvent<HTMLButtonElement>) => {
    const i = TABS.findIndex((t) => t.id === tab);
    let next = -1;
    if (e.key === "ArrowRight") next = (i + 1) % TABS.length;
    else if (e.key === "ArrowLeft") next = (i - 1 + TABS.length) % TABS.length;
    else if (e.key === "Home") next = 0;
    else if (e.key === "End") next = TABS.length - 1;
    if (next < 0) return;
    e.preventDefault();
    setTab(TABS[next].id);
    tabRefs.current[TABS[next].id]?.focus();
  };

  const scopes: { id: UsageScope; label: string }[] = [
    { id: "me", label: "Just me" },
    ...(isAdmin ? [{ id: "org" as const, label: "My organisation" }] : []),
    ...(ctx.data?.is_platform_admin ? [{ id: "all" as const, label: "All organisations" }] : []),
  ];

  const s = summary.data;
  const noActivity = !!s && s.total_actions === 0 && s.ai_calls === 0;

  return (
    <div className="space-y-6 p-4 sm:p-6">
      <div className="flex flex-wrap items-start justify-between gap-4">
        <div>
          <h1 className="text-2xl font-semibold">Usage</h1>
          <p className="mt-1 text-sm text-muted-foreground">
            Everything you&apos;ve done in JobShout, which AI models it used and what it cost.
          </p>
        </div>
        <div className="flex flex-wrap items-center gap-2">
          {scopes.length > 1 && (
            <label className="flex items-center gap-2 text-sm text-muted-foreground">
              <span className="sr-only sm:not-sr-only">Showing</span>
              <select
                value={scope}
                onChange={(e) => {
                  setScopeChoice(e.target.value as UsageScope);
                  setUser(null);
                }}
                aria-label="Whose usage to show"
                className="h-9 rounded-md border border-input bg-background px-2 text-sm font-medium text-foreground focus:outline-none focus:ring-2 focus:ring-ring"
              >
                {scopes.map((o) => (
                  <option key={o.id} value={o.id}>
                    {o.label}
                  </option>
                ))}
              </select>
            </label>
          )}
          {showCost && <CurrencyToggle value={currency} onChange={setCurrency} />}
        </div>
      </div>

      <DateRangePicker value={range} onChange={setRange} />

      {user && (
        <div className="flex items-center gap-2 text-sm">
          <span className="text-muted-foreground">Showing only</span>
          <span className="inline-flex items-center gap-1 rounded-full bg-accent px-3 py-1 font-medium text-accent-foreground">
            {user.name}
            <button
              type="button"
              onClick={() => setUser(null)}
              aria-label={`Stop filtering by ${user.name}`}
              className="rounded-full p-0.5 hover:bg-primary/10 focus:outline-none focus-visible:ring-2 focus-visible:ring-ring"
            >
              <X className="h-3.5 w-3.5" />
            </button>
          </span>
        </div>
      )}

      {summary.isError && (
        <div role="alert" className="rounded-xl border border-destructive/40 bg-destructive/5 p-4 text-sm text-destructive">
          Couldn&apos;t load your usage. Please refresh the page or try again in a moment.
        </div>
      )}

      <SummaryCards summary={s} loading={!ready || summary.isLoading} currency={currency} showCost={showCost} />

      <div>
        <div className="border-b border-border" role="tablist" aria-label="Usage views">
          {TABS.map((t) => (
            <button
              key={t.id}
              ref={(el) => {
                tabRefs.current[t.id] = el;
              }}
              id={`usage-tab-${t.id}`}
              type="button"
              role="tab"
              aria-selected={tab === t.id}
              aria-controls={`usage-panel-${t.id}`}
              tabIndex={tab === t.id ? 0 : -1}
              onClick={() => setTab(t.id)}
              onKeyDown={onTabKey}
              className={cn(
                "-mb-px border-b-2 px-4 py-2.5 text-sm font-medium focus:outline-none focus-visible:ring-2 focus-visible:ring-ring",
                tab === t.id ? "border-primary text-foreground" : "border-transparent text-muted-foreground hover:text-foreground"
              )}
            >
              {t.label}
            </button>
          ))}
        </div>

        <div id={`usage-panel-${tab}`} role="tabpanel" aria-labelledby={`usage-tab-${tab}`} className="pt-6">
          {tab === "overview" && (
            <div className="space-y-6">
              {noActivity ? (
                <EmptyState
                  icon={Clapperboard}
                  title="No activity yet. Try generating your first video!"
                  body="Everything you do in JobShout (agent runs, videos, tasks) will show up here with its cost."
                  action={
                    <Link
                      href={emptyAction.href}
                      className="inline-flex h-9 items-center rounded-md bg-primary px-4 text-sm font-semibold text-primary-foreground hover:opacity-90"
                    >
                      {emptyAction.label}
                    </Link>
                  }
                />
              ) : (
                <>
                  <div className="grid gap-4 lg:grid-cols-2">
                    <UsageOverTime buckets={chart.data} groupBy={groupBy} loading={chart.isLoading} />
                    <UsageByFeature summary={s} loading={summary.isLoading} />
                  </div>
                  {showCost && (
                    <div className="grid gap-4 lg:grid-cols-2">
                      <CostOverTime buckets={costs.data} groupBy={groupBy} currency={currency} loading={costs.isLoading} />
                      <CostByModel models={models.data?.models} currency={currency} loading={models.isLoading} />
                    </div>
                  )}
                </>
              )}
              {isAdmin && (
                <AdminSection query={query} summary={s} currency={currency} onPickUser={(id, name) => setUser({ id, name })} />
              )}
              <BudgetsSection />
              <FailuresSection />
            </div>
          )}
          {tab === "activity" && (
            <ActivityTab
              query={query}
              currency={currency}
              showCost={showCost}
              features={ctx.data?.features ?? []}
              emptyAction={emptyAction}
              initialAgent={linkedAgent}
            />
          )}
          {tab === "models" && <ModelsTab query={query} currency={currency} showCost={showCost} />}
        </div>
      </div>
    </div>
  );
}
