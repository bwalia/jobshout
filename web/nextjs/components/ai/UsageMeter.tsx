"use client";

import { AlertTriangle } from "lucide-react";
import { usageLevel } from "@/lib/ask-ai";
import { formatResetDate, USAGE } from "@/lib/strings/ai";
import { cn } from "@/lib/utils/cn";
import { useUsage } from "@/lib/hooks/useModelAccess";
import type { UsageMeter as Meter } from "@/lib/types/model-access";

const BAR: Record<ReturnType<typeof usageLevel>, string> = {
  ok: "bg-primary",
  warn: "bg-amber-500",
  critical: "bg-red-600",
  full: "bg-red-600",
};

/** One allowance: a bar, the count, and a warning from 80%. */
export function UsageBar({ meter, compact = false }: { meter: Meter; compact?: boolean }) {
  const level = usageLevel(meter.used, meter.limit);
  const pct = Math.min(100, Math.round((meter.used / Math.max(1, meter.limit)) * 100));
  const warning = level === "full" ? USAGE.full : level === "critical" ? USAGE.warn95 : level === "warn" ? USAGE.warn80 : "";
  const label = USAGE.scope(meter.kind, meter.provider, meter.model);
  return (
    <div className={cn(compact ? "space-y-1" : "space-y-1.5")}>
      {!compact && (
        <div className="flex items-baseline justify-between gap-2 text-xs">
          <span className="font-medium text-foreground">{label}</span>
          <span className="tabular-nums text-muted-foreground">{USAGE.meter(meter.used, meter.limit)}</span>
        </div>
      )}
      <div
        role="meter"
        aria-label={label}
        aria-valuemin={0}
        aria-valuemax={meter.limit}
        aria-valuenow={meter.used}
        aria-valuetext={USAGE.meter(meter.used, meter.limit)}
        className="h-1.5 overflow-hidden rounded-full bg-secondary"
      >
        <div className={cn("h-full rounded-full transition-all", BAR[level])} style={{ width: `${pct}%` }} />
      </div>
      {warning && (
        <p
          role="status"
          className={cn(
            "flex items-center gap-1 text-xs",
            level === "warn" ? "text-amber-800 dark:text-amber-300" : "text-red-700 dark:text-red-400"
          )}
        >
          <AlertTriangle className="h-3 w-3 shrink-0" aria-hidden />
          {warning} {compact ? USAGE.meter(meter.used, meter.limit) + "." : ""}
        </p>
      )}
    </div>
  );
}

/** Every allowance of the org's plan. Nothing when the plan has none. */
export function UsageMeters() {
  const { data: meters } = useUsage();
  if (!meters || meters.length === 0) return null;
  return (
    <div className="mt-5 rounded-lg border border-border p-4" data-testid="usage-meters">
      <div className="flex flex-wrap items-baseline justify-between gap-2">
        <h3 className="text-sm font-semibold">{USAGE.title}</h3>
        <span className="text-xs text-muted-foreground">{USAGE.resets(formatResetDate(meters[0].reset_at))}</span>
      </div>
      <p className="mt-0.5 text-xs text-muted-foreground">{USAGE.subtitle}</p>
      <div className="mt-3 grid gap-4 sm:grid-cols-2">
        {meters.map((m) => (
          <UsageBar key={`${m.kind}:${m.provider}:${m.model}`} meter={m} />
        ))}
      </div>
    </div>
  );
}
