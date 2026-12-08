"use client";

import { useCallback, useRef, useState } from "react";
import * as Dialog from "@radix-ui/react-dialog";
import { Loader2 } from "lucide-react";

import type { AgentEstimate } from "@/lib/api/agent-cost";
import { creditsInWords, rangeInWords } from "@/lib/agent-cost/format";
import { useAgentEstimate } from "@/lib/hooks/useAgentCost";
import { useUsageCurrency } from "@/lib/hooks/useUsage";
import { formatMoney, pick, type Currency } from "@/lib/money";
import { cn } from "@/lib/utils/cn";

/** The estimate as one short phrase: "~£0.45 (≈ 5 credits)", "Free", … */
export function estimateText(est: AgentEstimate | undefined, currency: Currency): { main: string; range: string | null } {
  if (!est) return { main: "", range: null };
  const total = pick(est.estimated_total, currency);
  const credits = creditsInWords(est.estimated_credits);
  if (est.free) return { main: "Free · self-hosted models", range: null };
  if (total == null) {
    // Real cost is hidden from this viewer: credits when the app has them.
    if (credits) return { main: `≈ ${credits}`, range: null };
    if (est.models.length === 0) return { main: "No AI cost", range: null };
    return { main: "Cost not available yet", range: null };
  }
  if (total === 0 && est.partial) return { main: "Cost not available yet", range: null };
  const main = `~${formatMoney(total, currency)}${credits ? ` (≈ ${credits})` : ""}${est.partial ? "+" : ""}`;
  const range = rangeInWords(pick(est.range_low, currency), pick(est.range_high, currency), currency);
  return { main, range };
}

/**
 * "Estimated cost: ~£0.45 (≈ 5 credits) · £0.30 – £0.60" for the run the
 * form describes, re-estimated as the inputs change. Sits next to a Run
 * button.
 */
export function EstimateLine({
  agentId,
  values,
  className,
}: {
  agentId: string | undefined;
  values: Record<string, string>;
  className?: string;
}) {
  const [currency] = useUsageCurrency();
  const { data, isLoading, isFetching, isError } = useAgentEstimate(agentId, values);
  if (!agentId) return null;
  const { main, range } = estimateText(data, currency);
  return (
    <p
      className={cn("flex min-w-0 flex-wrap items-center gap-x-1.5 text-xs text-muted-foreground", className)}
      aria-live="polite"
      data-testid="estimate-line"
    >
      {isLoading && !data ? (
        <span className="inline-block h-3 w-32 animate-pulse rounded bg-muted" aria-label="Estimating the cost" />
      ) : isError && !data ? (
        <span>Cost not available yet</span>
      ) : (
        <>
          <span>Estimated cost:</span>{" "}
          <span className="font-semibold tabular-nums text-foreground">{main}</span>
          {range && <span className="tabular-nums"> · {range}</span>}
          {data?.partial && <span title="A model in this run has no price yet, so it is not in the estimate"> · some steps unpriced</span>}
          {isFetching && <Loader2 className="h-3 w-3 animate-spin" aria-hidden />}
        </>
      )}
    </p>
  );
}

/**
 * Asks before an expensive run: guard(run) runs at once when the estimate is
 * under the server's threshold, otherwise after the user confirms. Render
 * dialog once.
 */
export function useCostConfirm(agentId: string | undefined, values: Record<string, string>) {
  const [currency] = useUsageCurrency();
  const { data } = useAgentEstimate(agentId, values);
  const [open, setOpen] = useState(false);
  const pending = useRef<(() => void) | null>(null);

  const total = data ? pick(data.estimated_total, "GBP") : null;
  const limit = data?.confirm_above_gbp ?? null;
  const needs = total != null && limit != null && limit > 0 && total > limit;

  const guard = useCallback(
    (run: () => void) => {
      if (!needs) {
        run();
        return;
      }
      pending.current = run;
      setOpen(true);
    },
    [needs]
  );

  const amount = data ? formatMoney(pick(data.estimated_total, currency), currency) : "";
  const dialog = (
    <Dialog.Root open={open} onOpenChange={setOpen}>
      <Dialog.Portal>
        <Dialog.Overlay className="fixed inset-0 z-50 bg-black/50" />
        <Dialog.Content
          className="fixed left-1/2 top-1/2 z-50 w-[calc(100vw-2rem)] max-w-sm -translate-x-1/2 -translate-y-1/2 rounded-lg border border-border bg-background p-5 shadow-lg focus:outline-none"
          data-testid="cost-confirm"
        >
          <Dialog.Title className="text-base font-semibold">This run will cost about {amount}</Dialog.Title>
          <Dialog.Description className="mt-1 text-sm text-muted-foreground">
            That&apos;s more than usual for one run. Continue?
          </Dialog.Description>
          <div className="mt-5 flex justify-end gap-2">
            <Dialog.Close className="rounded-md px-3 py-1.5 text-sm font-medium text-muted-foreground hover:bg-secondary hover:text-foreground">
              Cancel
            </Dialog.Close>
            <button
              type="button"
              autoFocus
              onClick={() => {
                setOpen(false);
                const run = pending.current;
                pending.current = null;
                run?.();
              }}
              className="rounded-md bg-primary px-3 py-1.5 text-sm font-semibold text-primary-foreground hover:opacity-90"
            >
              Run it
            </button>
          </div>
        </Dialog.Content>
      </Dialog.Portal>
    </Dialog.Root>
  );
  return { guard, dialog };
}
