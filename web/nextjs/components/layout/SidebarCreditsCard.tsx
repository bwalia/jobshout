"use client";

import Link from "next/link";
import { useCredits } from "@/lib/hooks/useCredits";
import { formatResetDate } from "@/lib/strings/ai";
import { cn } from "@/lib/utils/cn";

/** This month's AI credits: used / limit, a bar (red over the limit), plan and reset date. */
export function SidebarCreditsCard() {
  const credits = useCredits();
  if (!credits) return null;
  const { meter, planName, resetAt, over: overBy, enforced } = credits;
  const over = meter.used > meter.limit;
  const full = meter.used >= meter.limit;
  const pct = Math.min(100, Math.round((meter.used / Math.max(1, meter.limit)) * 100));
  const reset = formatResetDate(resetAt);
  const valueText = `${meter.used.toLocaleString()} of ${meter.limit.toLocaleString()} used`;

  return (
    <Link
      href="/panel/usage"
      className="mx-2 mb-1.5 block rounded-xl border border-border-soft bg-background/60 px-3 py-2.5 transition-colors hover:border-border"
      data-testid="sidebar-credits"
    >
      <div className="flex items-baseline justify-between gap-2">
        <span className="text-2xs font-semibold uppercase tracking-wide text-muted-foreground">AI credits</span>
        <span className={cn("text-xs font-semibold tabular-nums", full ? "text-destructive" : "text-foreground")}>
          {meter.used.toLocaleString()}
          <span className="font-normal text-muted-foreground"> / {meter.limit.toLocaleString()}</span>
        </span>
      </div>
      <div
        role="meter"
        aria-label="AI credits this month"
        aria-valuemin={0}
        aria-valuemax={meter.limit}
        aria-valuenow={Math.min(meter.used, meter.limit)}
        aria-valuetext={valueText}
        className="mt-1.5 h-1.5 overflow-hidden rounded-full bg-secondary"
      >
        <div
          className={cn("h-full rounded-full transition-all", full ? "bg-destructive" : "bg-primary")}
          style={{ width: `${pct}%` }}
        />
      </div>
      <p className="mt-1.5 flex justify-between gap-2 text-2xs leading-4 text-muted-foreground">
        <span className="truncate" title={over && !enforced ? "Limits aren't enforced during the preview" : undefined}>
          {planName} plan
          {over ? ` · ${overBy.toLocaleString()} over${enforced ? "" : " (not enforced)"}` : ""}
        </span>
        {reset && <span className="shrink-0">Resets {reset}</span>}
      </p>
    </Link>
  );
}
