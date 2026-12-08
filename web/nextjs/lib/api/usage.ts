import { apiClient } from "./client";
import type { Money } from "@/lib/money";

/** Whose usage a report covers. */
export type UsageScope = "me" | "org" | "all";
export type UsageGroupBy = "day" | "week" | "month";
export type UsageStatus = "success" | "failed" | "cancelled" | "running";
export type CostSource = "calculated" | "provider" | "self_hosted" | "missing" | "estimated";

export interface UsageContext {
  is_admin: boolean;
  is_platform_admin: boolean;
  /** Whether provider costs are shown to this viewer. */
  show_cost: boolean;
  fx_usd_gbp: number;
  fx_updated_at: string;
  features: string[];
  default_scope: UsageScope;
}

export interface ModelRef {
  provider: string;
  model: string;
  calls: number;
  cost: Money;
}

export interface FeatureCount {
  feature: string;
  actions: number;
  failed: number;
  cost: Money;
}

export interface PeriodTotals {
  total_actions: number;
  videos_generated: number;
  agent_runs: number;
  tasks_run: number;
  ai_cost: Money;
}

export interface UsageSummary extends PeriodTotals {
  from: string;
  to: string;
  failed_actions: number;
  ai_calls: number;
  unpriced_calls: number;
  most_used_model: ModelRef | null;
  most_expensive_model: ModelRef | null;
  by_feature: FeatureCount[];
  previous?: PeriodTotals;
  platform_cost?: Money;
  own_key_cost?: Money;
}

export interface UsageEvent {
  id: string;
  created_at: string;
  user_id?: string;
  user_name?: string;
  feature: string;
  action: string;
  description: string;
  agent_name?: string;
  resource_type?: string;
  resource_id?: string;
  resource_name?: string;
  link?: string;
  task_id?: string;
  quantity?: number;
  unit?: string;
  status: UsageStatus | string;
  error?: string;
  duration_ms?: number;
  source?: string;
  models: string[];
  ai_calls: number;
  cost: Money;
  cost_unknown: boolean;
  metadata?: Record<string, unknown>;
}

export interface UsageEventPage {
  data: UsageEvent[];
  total: number;
  page: number;
  per_page: number;
}

export interface UsageCall {
  id: string;
  created_at: string;
  provider: string;
  model: string;
  model_type: string;
  stage?: string;
  input_tokens: number | null;
  output_tokens: number | null;
  cached_tokens: number | null;
  units: number | null;
  unit_type?: string;
  cost: Money;
  cost_source: CostSource | string;
  input_price_per_m?: number | null;
  output_price_per_m?: number | null;
  unit_price?: number | null;
  status: string;
  latency_ms: number;
  key_source?: string;
}

export interface UsageEventDetail extends UsageEvent {
  calls: UsageCall[];
}

export interface UsageBucket {
  start: string;
  actions: number;
  failed: number;
  by_feature: Record<string, number>;
}

export interface CostBucket {
  start: string;
  total: Money;
  by_model: Record<string, Money>;
}

export interface ModelUsage {
  provider: string;
  model: string;
  model_type: string;
  calls: number;
  failed: number;
  input_tokens: number;
  output_tokens: number;
  cached_tokens: number;
  units: number;
  unit_type?: string;
  cost: Money;
  avg_cost: Money;
  unpriced_calls: number;
  self_hosted: boolean;
}

export interface AgentCost {
  agent: string;
  runs: number;
  cost: Money;
}

export interface ModelReport {
  models: ModelUsage[];
  by_feature: FeatureCount[];
  by_agent: AgentCost[];
}

export interface UserTotal {
  user_id: string | null;
  name: string;
  email: string;
  org_id: string | null;
  actions: number;
  ai_calls: number;
  cost: Money;
}

export interface ModelPrice {
  provider: string;
  model: string;
  model_type: string;
  input_per_m: number | null;
  cached_input_per_m: number | null;
  output_per_m: number | null;
  unit_price: number | null;
  unit_type: string;
  self_hosted: boolean;
  effective_from: string;
  source_url: string;
}

/** Period and viewer, shared by every report. */
export interface UsageQuery {
  from: string;
  to: string;
  scope: UsageScope;
  tz?: string;
  user_id?: string;
}

/** The activity list's filters. */
export interface UsageEventFilters {
  feature?: string;
  action?: string;
  agent?: string;
  status?: string;
  model?: string;
  search?: string;
}

/** Drops empty values so the query string stays clean. */
function params(obj: object): Record<string, string | number> {
  const out: Record<string, string | number> = {};
  for (const [k, v] of Object.entries(obj)) {
    if (v !== undefined && v !== null && v !== "") out[k] = v as string | number;
  }
  return out;
}

export async function getUsageContext(): Promise<UsageContext> {
  const { data } = await apiClient.get<UsageContext>("/usage/context");
  return data;
}

export async function getUsageSummaryReport(q: UsageQuery): Promise<UsageSummary> {
  const { data } = await apiClient.get<UsageSummary>("/usage/summary", { params: params(q) });
  return data;
}

export async function getUsageEvents(
  q: UsageQuery & UsageEventFilters & { page: number; limit: number }
): Promise<UsageEventPage> {
  const { data } = await apiClient.get<UsageEventPage>("/usage/events", { params: params(q) });
  return data;
}

export async function getUsageEvent(id: string, scope: UsageScope): Promise<UsageEventDetail> {
  const { data } = await apiClient.get<UsageEventDetail>(`/usage/events/${encodeURIComponent(id)}`, {
    params: { scope },
  });
  return data;
}

export async function getUsageChart(q: UsageQuery & { groupBy: UsageGroupBy }): Promise<UsageBucket[]> {
  const { data } = await apiClient.get<UsageBucket[]>("/usage/chart", { params: params(q) });
  return data ?? [];
}

export async function getUsageCosts(q: UsageQuery & { groupBy: UsageGroupBy }): Promise<CostBucket[]> {
  const { data } = await apiClient.get<CostBucket[]>("/usage/costs", { params: params(q) });
  return data ?? [];
}

export async function getUsageModels(q: UsageQuery): Promise<ModelReport> {
  const { data } = await apiClient.get<ModelReport>("/usage/models", { params: params(q) });
  return data;
}

export async function getUsageUsers(q: UsageQuery & { limit?: number }): Promise<UserTotal[]> {
  const { data } = await apiClient.get<UserTotal[]>("/usage/users", { params: params(q) });
  return data ?? [];
}

export async function getModelPrices(): Promise<ModelPrice[]> {
  const { data } = await apiClient.get<ModelPrice[]>("/usage/prices");
  return data ?? [];
}

/** Downloads the filtered activity as CSV (through apiClient, so it is authenticated). */
export async function downloadUsageCsv(q: UsageQuery & UsageEventFilters): Promise<void> {
  const { data, headers } = await apiClient.get<Blob>("/usage/export", {
    params: params({ ...q, format: "csv" }),
    responseType: "blob",
    timeout: 120_000,
  });
  const disposition = String(headers["content-disposition"] ?? "");
  const match = /filename="?([^";]+)"?/i.exec(disposition);
  const name = match?.[1] ?? `jobshout-usage-${q.from.slice(0, 10)}-to-${q.to.slice(0, 10)}.csv`;
  const url = URL.createObjectURL(data);
  const a = document.createElement("a");
  a.href = url;
  a.download = name;
  document.body.appendChild(a);
  a.click();
  a.remove();
  setTimeout(() => URL.revokeObjectURL(url), 1000);
}
