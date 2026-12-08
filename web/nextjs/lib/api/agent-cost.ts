import { apiClient } from "./client";
import type { Money } from "@/lib/money";

/**
 * An agent's models and costs, for its page. Amounts come from the same
 * price list and per-call records as the Usage tab, so they agree with it.
 * Every Money is null when the viewer may not see real cost.
 */

export interface PriceView {
  known: boolean;
  self_hosted: boolean;
  /** USD per 1M tokens. */
  input_per_m?: number | null;
  output_per_m?: number | null;
  /** USD per unit_type. */
  unit_price?: number | null;
  unit_type?: string;
  effective_from?: string;
}

/** One step of the agent's run and the model it runs on next. */
export interface AgentStep {
  key: string;
  label: string;
  does: string;
  /** text | image | video | audio | embedding */
  kind: string;
  provider: string;
  model: string;
  /** An outside service that picks its own models (Strix). */
  service?: string;
  /** The server doesn't make this step now (a setting, or nothing configured). */
  off: boolean;
  price: PriceView;
  unit_type?: string;
  scale_by?: string;
  optional?: string;
  /** The agent's own model runs this step (it can be changed). */
  choosable: boolean;
}

export interface ModelChoice {
  provider: string;
  model: string;
  /** fast | balanced | frontier | self_hosted | "" */
  tier: string;
  label: string;
  price: PriceView;
  typical_run_cost: Money | null;
  current: boolean;
}

export interface AgentModels {
  agent_id: string;
  agent_name: string;
  steps: AgentStep[];
  choices: ModelChoice[] | null;
  show_cost: boolean;
  is_admin: boolean;
  fx_usd_gbp: number;
  /** The app has credits. */
  credits: boolean;
  credit_gbp: number | null;
}

export interface EstimateLine {
  step: string;
  label: string;
  does?: string;
  kind: string;
  provider: string;
  model: string;
  service?: string;
  estimated_units: number;
  unit_type: string;
  estimated_cost: Money | null;
  self_hosted: boolean;
  /** price | history | both */
  basis?: string;
}

export interface AgentEstimate {
  models: EstimateLine[];
  estimated_total: Money;
  range_low: Money;
  range_high: Money;
  estimated_total_gbp: number | null;
  range_low_gbp: number | null;
  range_high_gbp: number | null;
  estimated_credits: number | null;
  past_runs: number;
  partial: boolean;
  free: boolean;
  confirm_above_gbp?: number | null;
}

export interface RunModel {
  provider: string;
  model: string;
  model_type: string;
  stage?: string;
  step?: string;
  step_label?: string;
  does?: string;
  calls: number;
  input_tokens: number;
  output_tokens: number;
  units: number;
  unit_type?: string;
  cost: Money;
  unpriced_calls: number;
  self_hosted: boolean;
  last_at: string;
}

export interface AgentRunCost {
  event_id: string;
  task_id?: string;
  title: string;
  /** running | success | failed | cancelled */
  status: string;
  error?: string;
  started_at: string;
  ended_at?: string;
  duration_ms?: number | null;
  calls: number;
  cost: Money;
  unpriced_calls: number;
  credits: number | null;
  models: RunModel[];
  current?: RunModel | null;
}

export interface ModelCost {
  provider: string;
  model: string;
  model_type: string;
  calls: number;
  cost: Money;
  unpriced_calls: number;
}

export interface DayCost {
  day: string;
  runs: number;
  cost: Money;
}

export interface AgentUsageStats {
  from: string;
  to: string;
  runs: number;
  failed_runs: number;
  total_cost: Money;
  average_cost: Money;
  last_run_cost: Money | null;
  last_run_at?: string | null;
  cost_today: Money;
  cost_this_month: Money;
  runs_this_month: number;
  unpriced_calls: number;
  by_model: ModelCost[];
  daily: DayCost[];
  credits_this_month: number | null;
}

export async function fetchAgentModels(agentId: string): Promise<AgentModels> {
  const { data } = await apiClient.get<AgentModels>(`/agents/${agentId}/cost/models`);
  return data;
}

export async function fetchAgentEstimate(agentId: string, values: Record<string, string>): Promise<AgentEstimate> {
  const { data } = await apiClient.post<AgentEstimate>(`/agents/${agentId}/estimate`, { values });
  return data;
}

/** One run's cost so far, or its receipt; taskId "latest" is the newest. Null: no runs yet. */
export async function fetchAgentRunCost(agentId: string, taskId: string): Promise<AgentRunCost | null> {
  const res = await apiClient.get<AgentRunCost | "">(`/agents/${agentId}/cost/runs/${taskId}`);
  return res.status === 204 || !res.data ? null : (res.data as AgentRunCost);
}

export async function fetchAgentUsage(
  agentId: string,
  q: { from?: string; to?: string; tz?: string } = {}
): Promise<AgentUsageStats> {
  const { data } = await apiClient.get<AgentUsageStats>(`/agents/${agentId}/usage`, { params: q });
  return data;
}
