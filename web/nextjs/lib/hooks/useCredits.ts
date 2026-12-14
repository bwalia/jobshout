"use client";

import { useMemo } from "react";
import { useModelAccess, useUsage } from "@/lib/hooks/useModelAccess";
import type { UsageMeter } from "@/lib/types/model-access";

/** Where "Upgrade plan" goes: the subscription section of Models & providers. */
export const UPGRADE_PLAN_HREF = "/panel/llm-providers#subscription";

export interface CreditSummary {
  /** The text allowance nearest its limit (the one that blocks chat first). */
  meter: UsageMeter;
  planName: string;
  resetAt: string;
  /** used >= limit */
  usedUp: boolean;
  /** Credits used past the limit (0 when within it). */
  over: number;
  /**
   * Whether the limit stops calls (MODEL_ACCESS_ENFORCE=on). In preview
   * ("log"/"off") calls past it still run and are still counted, which is how
   * "87 / 50" happens; every surface says so instead of "used up".
   */
  enforced: boolean;
}

/**
 * The AI credits the sidebar and Ask AI show: this month's text allowance on
 * JobShout's keys, from the same usage meters as the Usage panel. Undefined
 * while loading, or when the plan has no text allowance.
 */
export function useCredits(): CreditSummary | undefined {
  const { data: meters } = useUsage();
  const { data: access } = useModelAccess();
  return useMemo(() => {
    const text = (meters ?? []).filter((m) => m.kind === "text" && m.limit > 0);
    if (text.length === 0) return undefined;
    const meter = text.reduce((a, b) => (b.used / b.limit > a.used / a.limit ? b : a));
    const sub = access?.subscription;
    const plan = sub?.active ? access?.plans.find((p) => p.code === sub.plan_code) : undefined;
    return {
      meter,
      planName: plan?.name ?? "Free",
      resetAt: meter.reset_at,
      usedUp: meter.used >= meter.limit,
      over: Math.max(0, meter.used - meter.limit),
      enforced: access?.enforcement === "on",
    };
  }, [meters, access]);
}
