import { keepPreviousData, useQuery, type UseQueryResult } from "@tanstack/react-query";
import { useEffect } from "react";
import { create } from "zustand";
import {
  getModelPrices,
  getUsageChart,
  getUsageContext,
  getUsageCosts,
  getUsageEvent,
  getUsageEvents,
  getUsageModels,
  getUsageSummaryReport,
  getUsageUsers,
  type UsageEventFilters,
  type UsageGroupBy,
  type UsageQuery,
  type UsageScope,
} from "@/lib/api/usage";
import type { Currency } from "@/lib/money";
import {
  getBudgetAlerts,
  getBudgets,
  getTopAgentsBySpend,
  getUsageAnomalies,
  getUsageSummary,
  getUsageTimeSeries,
  type AgentAnalytics,
  type AnomalyAlert,
  type BudgetAlert,
  type OrgBudget,
  type OrgUsageSummary,
  type UsageRange,
  type UsageRollup,
} from "@/lib/api/analytics";

export type UsagePeriod = "7d" | "30d" | "month";

export function usageRange(period: UsagePeriod): UsageRange {
  const to = new Date();
  const from = new Date(to);
  if (period === "7d") from.setDate(from.getDate() - 7);
  else if (period === "30d") from.setDate(from.getDate() - 30);
  else {
    from.setDate(1);
    from.setHours(0, 0, 0, 0);
  }
  return { from: from.toISOString(), to: to.toISOString() };
}

export const usageKeys = {
  all: ["usage"] as const,
  summary: (period: UsagePeriod) => [...usageKeys.all, "summary", period] as const,
  series: (period: UsagePeriod) => [...usageKeys.all, "series", period] as const,
  topAgents: (period: UsagePeriod) => [...usageKeys.all, "top", period] as const,
  anomalies: (period: UsagePeriod) => [...usageKeys.all, "anomalies", period] as const,
  budgets: () => [...usageKeys.all, "budgets"] as const,
  alerts: () => [...usageKeys.all, "alerts"] as const,
};

export function useUsageSummary(period: UsagePeriod): UseQueryResult<OrgUsageSummary> {
  return useQuery({
    queryKey: usageKeys.summary(period),
    queryFn: () => getUsageSummary(usageRange(period)),
  });
}

export function useUsageSeries(period: UsagePeriod): UseQueryResult<UsageRollup[]> {
  return useQuery({
    queryKey: usageKeys.series(period),
    queryFn: () => getUsageTimeSeries({ ...usageRange(period), granularity: "daily" }),
  });
}

export function useTopSpendAgents(period: UsagePeriod): UseQueryResult<AgentAnalytics[]> {
  return useQuery({
    queryKey: usageKeys.topAgents(period),
    queryFn: () => getTopAgentsBySpend(usageRange(period), 10),
  });
}

export function useUsageAnomalies(period: UsagePeriod): UseQueryResult<AnomalyAlert[]> {
  return useQuery({
    queryKey: usageKeys.anomalies(period),
    queryFn: () => getUsageAnomalies(usageRange(period)),
  });
}

export function useBudgets(): UseQueryResult<OrgBudget[]> {
  return useQuery({
    queryKey: usageKeys.budgets(),
    queryFn: getBudgets,
  });
}

export function useBudgetAlerts(): UseQueryResult<BudgetAlert[]> {
  return useQuery({
    queryKey: usageKeys.alerts(),
    queryFn: getBudgetAlerts,
  });
}

// ── Usage dashboard ─────────────────────────────────────────────────────────


export const usageReportKeys = {
  all: ["usage-report"] as const,
  context: () => [...usageReportKeys.all, "context"] as const,
  summary: (q: UsageQuery) => [...usageReportKeys.all, "summary", q] as const,
  events: (q: object) => [...usageReportKeys.all, "events", q] as const,
  event: (id: string, scope: UsageScope) => [...usageReportKeys.all, "event", id, scope] as const,
  chart: (q: object) => [...usageReportKeys.all, "chart", q] as const,
  costs: (q: object) => [...usageReportKeys.all, "costs", q] as const,
  models: (q: UsageQuery) => [...usageReportKeys.all, "models", q] as const,
  users: (q: UsageQuery) => [...usageReportKeys.all, "users", q] as const,
  prices: () => [...usageReportKeys.all, "prices"] as const,
};

export function useUsageContext() {
  return useQuery({ queryKey: usageReportKeys.context(), queryFn: getUsageContext, staleTime: 5 * 60_000 });
}

export function useUsageReportSummary(q: UsageQuery, enabled = true) {
  return useQuery({
    queryKey: usageReportKeys.summary(q),
    queryFn: () => getUsageSummaryReport(q),
    placeholderData: keepPreviousData,
    enabled,
  });
}

export function useUsageEvents(q: UsageQuery & UsageEventFilters & { page: number; limit: number }, enabled = true) {
  return useQuery({
    queryKey: usageReportKeys.events(q),
    queryFn: () => getUsageEvents(q),
    placeholderData: keepPreviousData,
    enabled,
  });
}

export function useUsageEvent(id: string | null, scope: UsageScope) {
  return useQuery({
    queryKey: usageReportKeys.event(id ?? "", scope),
    queryFn: () => getUsageEvent(id as string, scope),
    enabled: !!id,
  });
}

export function useUsageChart(q: UsageQuery & { groupBy: UsageGroupBy }, enabled = true) {
  return useQuery({
    queryKey: usageReportKeys.chart(q),
    queryFn: () => getUsageChart(q),
    placeholderData: keepPreviousData,
    enabled,
  });
}

export function useUsageCosts(q: UsageQuery & { groupBy: UsageGroupBy }, enabled = true) {
  return useQuery({
    queryKey: usageReportKeys.costs(q),
    queryFn: () => getUsageCosts(q),
    placeholderData: keepPreviousData,
    enabled,
  });
}

export function useUsageModels(q: UsageQuery, enabled = true) {
  return useQuery({
    queryKey: usageReportKeys.models(q),
    queryFn: () => getUsageModels(q),
    placeholderData: keepPreviousData,
    enabled,
  });
}

export function useUsageUsers(q: UsageQuery, enabled: boolean) {
  return useQuery({
    queryKey: usageReportKeys.users(q),
    queryFn: () => getUsageUsers({ ...q, limit: 10 }),
    enabled,
  });
}

export function useModelPrices(enabled: boolean) {
  return useQuery({ queryKey: usageReportKeys.prices(), queryFn: getModelPrices, staleTime: 60 * 60_000, enabled });
}

const CURRENCY_KEY = "jobshout.usage.currency";

/** The currency shared by every money figure on screen (Usage tab, agent pages). */
const useCurrencyStore = create<{ currency: Currency; loaded: boolean; set: (c: Currency) => void; load: () => void }>(
  (set, get) => ({
    currency: "GBP",
    loaded: false,
    set: (c) => {
      set({ currency: c });
      try {
        localStorage.setItem(CURRENCY_KEY, c);
      } catch {
        /* storage unavailable */
      }
    },
    load: () => {
      if (get().loaded) return;
      try {
        const saved = localStorage.getItem(CURRENCY_KEY);
        set({ loaded: true, ...(saved === "GBP" || saved === "USD" ? { currency: saved } : {}) });
      } catch {
        set({ loaded: true });
      }
    },
  })
);

/**
 * The dashboard's currency, remembered in this browser and shared by every
 * screen that shows money, so £/$ changes everywhere at once. GBP by default.
 */
export function useUsageCurrency(): [Currency, (c: Currency) => void] {
  const currency = useCurrencyStore((s) => s.currency);
  const set = useCurrencyStore((s) => s.set);
  const load = useCurrencyStore((s) => s.load);
  useEffect(() => load(), [load]);
  return [currency, set];
}
