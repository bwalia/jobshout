"use client";

import { useEffect, useState } from "react";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import { create } from "zustand";

import {
  fetchAgentEstimate,
  fetchAgentModels,
  fetchAgentRunCost,
  fetchAgentUsage,
  type AgentRunCost,
} from "@/lib/api/agent-cost";
import { localTimeZone } from "@/lib/usage/format";

export const agentCostKeys = {
  all: ["agent-cost"] as const,
  models: (agentId: string) => [...agentCostKeys.all, "models", agentId] as const,
  estimate: (agentId: string, values: Record<string, string>) =>
    [...agentCostKeys.all, "estimate", agentId, values] as const,
  run: (agentId: string, taskId: string) => [...agentCostKeys.all, "run", agentId, taskId] as const,
  usage: (agentId: string) => [...agentCostKeys.all, "usage", agentId] as const,
};

/**
 * What the agent's launch form holds right now, shared so the cost panel can
 * estimate the run the user is about to start. The form that owns the inputs
 * publishes them; the panel reads them.
 */
interface CostInputsState {
  values: Record<string, Record<string, string>>;
  /** The run launched last from this browser, per agent: the panel follows it. */
  launched: Record<string, string>;
  setValues: (agentId: string, values: Record<string, string>) => void;
  setLaunched: (agentId: string, taskId: string) => void;
}

export const useCostInputs = create<CostInputsState>((set) => ({
  values: {},
  launched: {},
  setValues: (agentId, values) => set((s) => ({ values: { ...s.values, [agentId]: values } })),
  setLaunched: (agentId, taskId) => set((s) => ({ launched: { ...s.launched, [agentId]: taskId } })),
}));

/** Publishes a form's values as the inputs of the agent's next run. */
export function usePublishCostInputs(agentId: string | undefined, values: Record<string, string>) {
  const setValues = useCostInputs((s) => s.setValues);
  const key = JSON.stringify(values);
  useEffect(() => {
    if (agentId) setValues(agentId, JSON.parse(key) as Record<string, string>);
  }, [agentId, key, setValues]);
}

/** value, once it has stopped changing for ms. */
export function useDebounced<T>(value: T, ms = 400): T {
  const [v, setV] = useState(value);
  useEffect(() => {
    const t = setTimeout(() => setV(value), ms);
    return () => clearTimeout(t);
  }, [value, ms]);
  return v;
}

export function useAgentModels(agentId: string | undefined) {
  return useQuery({
    queryKey: agentCostKeys.models(agentId ?? ""),
    queryFn: () => fetchAgentModels(agentId!),
    enabled: Boolean(agentId),
    staleTime: 60_000,
  });
}

/** The estimate for values, re-asked 400 ms after they stop changing. */
export function useAgentEstimate(agentId: string | undefined, values: Record<string, string> | undefined) {
  const debounced = useDebounced(values ?? {}, 400);
  return useQuery({
    queryKey: agentCostKeys.estimate(agentId ?? "", debounced),
    queryFn: () => fetchAgentEstimate(agentId!, debounced),
    enabled: Boolean(agentId),
    staleTime: 30_000,
    placeholderData: (prev) => prev,
  });
}

const LIVE_POLL_MS = 3000;

/**
 * A run's cost: polled every few seconds while it is running, so the number
 * ticks up as each AI call is recorded, then left alone once it finishes.
 */
export function useAgentRunCost(agentId: string | undefined, taskId = "latest") {
  const qc = useQueryClient();
  const q = useQuery<AgentRunCost | null>({
    queryKey: agentCostKeys.run(agentId ?? "", taskId),
    queryFn: () => fetchAgentRunCost(agentId!, taskId),
    enabled: Boolean(agentId),
    // Poll while the run works, and while a run just launched hasn't been
    // recorded yet.
    refetchInterval: (query) =>
      query.state.data?.status === "running" || (taskId !== "latest" && query.state.data === null) ? LIVE_POLL_MS : false,
    refetchIntervalInBackground: false,
  });
  // When a run finishes, the totals change too.
  const status = q.data?.status;
  useEffect(() => {
    if (agentId && status && status !== "running") {
      void qc.invalidateQueries({ queryKey: agentCostKeys.usage(agentId) });
    }
  }, [agentId, status, qc]);
  return q;
}

/** The viewer's totals for the agent: this month, and per day for 30 days. */
export function useAgentUsage(agentId: string | undefined) {
  return useQuery({
    queryKey: agentCostKeys.usage(agentId ?? ""),
    queryFn: () => fetchAgentUsage(agentId!, { tz: localTimeZone() }),
    enabled: Boolean(agentId),
    staleTime: 60_000,
  });
}
