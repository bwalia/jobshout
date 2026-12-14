"use client";

import Link from "next/link";
import { AlertTriangle } from "lucide-react";
import { MODEL_ACCESS_PAGE } from "@/lib/api/model-access";
import { UPGRADE_PLAN_HREF, useCredits } from "@/lib/hooks/useCredits";
import { ASK_AI, formatResetDate } from "@/lib/strings/ai";
import { cn } from "@/lib/utils/cn";

/**
 * The credits warning, once this month's allowance is used: the same
 * numbers as the sidebar card, on Home's Ask AI and in the Chat composer.
 * While limits aren't enforced it says chat keeps working.
 */
export function CreditsNotice({ testId = "credits-notice", className }: { testId?: string; className?: string }) {
  const credits = useCredits();
  if (!credits?.usedUp) return null;
  const { meter, planName, enforced } = credits;
  const say = enforced ? ASK_AI.quotaUsedUp : ASK_AI.quotaOverNotEnforced;
  return (
    <div
      role="status"
      data-testid={testId}
      className={cn(
        "flex flex-col gap-3 rounded-xl border border-warning-border bg-warning-box p-3.5 sm:flex-row sm:items-center",
        className
      )}
    >
      <p className="flex flex-1 items-start gap-2 text-sm leading-snug text-warning-foreground">
        <AlertTriangle className="mt-0.5 h-4 w-4 shrink-0" aria-hidden />
        {say(meter.used, meter.limit, planName, formatResetDate(meter.reset_at))}
      </p>
      <div className="flex shrink-0 flex-wrap gap-2">
        <Link
          href={MODEL_ACCESS_PAGE}
          className="inline-flex min-h-10 items-center rounded-button border border-border bg-card px-3 text-sm font-semibold text-foreground hover:bg-secondary"
        >
          {ASK_AI.useOwnKey}
        </Link>
        <Link
          href={UPGRADE_PLAN_HREF}
          className="inline-flex min-h-10 items-center rounded-button bg-primary px-3 text-sm font-semibold text-primary-foreground hover:opacity-90"
        >
          {ASK_AI.upgradePlan}
        </Link>
      </div>
    </div>
  );
}
