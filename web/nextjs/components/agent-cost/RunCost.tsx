"use client";

import { useState } from "react";
import Link from "next/link";
import * as Dialog from "@radix-ui/react-dialog";
import { Activity, ArrowRight, ChevronDown, Receipt, X } from "lucide-react";

import type { AgentRunCost, RunModel } from "@/lib/api/agent-cost";
import { creditsInWords, friendlyModel, usedInWords } from "@/lib/agent-cost/format";
import { formatMoney, pick, type Currency } from "@/lib/money";
import { formatDuration, providerLabel } from "@/lib/usage/format";
import { cn } from "@/lib/utils/cn";
import { ProviderMark } from "./parts";

/** The Usage tab's activity, filtered to this agent. */
export function usageHrefFor(agentName: string): string {
  return `/panel/usage?tab=activity&agent=${encodeURIComponent(agentName)}`;
}

function costText(run: AgentRunCost, currency: Currency): string {
  const v = pick(run.cost, currency);
  const credits = creditsInWords(run.credits);
  if (v == null) return credits ?? "Hidden";
  return `${formatMoney(v, currency)}${credits ? ` (${credits})` : ""}${run.unpriced_calls > 0 ? "+" : ""}`;
}

/** "Cost so far: £0.12 · Now using: Kokoro for voice", while a run works. */
export function LiveRunCost({ run, currency }: { run: AgentRunCost; currency: Currency }) {
  const cur = run.current;
  return (
    <div className="rounded-lg border border-sky-200 bg-sky-50/60 p-3 dark:border-sky-900 dark:bg-sky-950/30" data-testid="live-run-cost">
      <div className="flex flex-wrap items-baseline justify-between gap-2">
        <p className="flex items-center gap-1.5 text-sm">
          <Activity className="h-4 w-4 animate-pulse text-sky-600" aria-hidden />
          <span className="text-muted-foreground">Cost so far:</span>{" "}
          {/* Polite: a screen reader hears the new total, not every tick. */}
          <span className="font-semibold tabular-nums transition-all" aria-live="polite" aria-atomic="true">
            {costText(run, currency)}
          </span>
        </p>
        {" "}
        <span className="text-xs text-muted-foreground">{run.calls} AI call{run.calls === 1 ? "" : "s"}</span>
      </div>
      <p className="mt-1 truncate text-xs text-muted-foreground">
        {cur ? (
          <>
            Now using: <span className="font-medium text-foreground">{friendlyModel(cur.model, cur.provider)}</span>
            {cur.step_label ? ` for ${cur.step_label.toLowerCase()}` : ""}
          </>
        ) : (
          "Starting…"
        )}
      </p>
    </div>
  );
}

function Breakdown({ run, currency }: { run: AgentRunCost; currency: Currency }) {
  return (
    <ul className="divide-y divide-border" aria-label="Cost by model">
      {run.models.map((m: RunModel, i) => {
        const v = pick(m.cost, currency);
        return (
          <li key={`${m.provider}/${m.model}/${m.stage}/${i}`} className="flex items-center gap-2 py-2 text-sm">
            <ProviderMark provider={m.provider} />
            <span className="min-w-0 flex-1">
              <span className="block truncate">
                <span className="font-medium">{friendlyModel(m.model, m.provider)}</span>
                {m.step_label && <span className="text-muted-foreground"> · {m.step_label}</span>}
                <span className="text-muted-foreground"> · {usedInWords(m)}</span>
              </span>
              <span className="block text-xs text-muted-foreground">
                {providerLabel(m.provider)}
                {m.unpriced_calls > 0 ? " · price not available yet" : ""}
              </span>
            </span>
            <span className="shrink-0 tabular-nums">
              {m.self_hosted ? "Free" : v == null ? "—" : formatMoney(v, currency)}
            </span>
          </li>
        );
      })}
      {run.models.length === 0 && <li className="py-2 text-sm text-muted-foreground">No AI calls were recorded for this run.</li>}
    </ul>
  );
}

/**
 * The receipt of a finished run, one line until opened: "Cost: £0.43 ·
 * View breakdown". The breakdown opens in place on a wide screen and as a
 * bottom sheet on a phone.
 */
export function RunReceipt({ run, currency, agentName }: { run: AgentRunCost; currency: Currency; agentName: string }) {
  const [open, setOpen] = useState(false);
  const [sheet, setSheet] = useState(false);
  const usageHref = usageHrefFor(agentName);
  const failed = run.status === "failed" || run.status === "cancelled";
  const summary = (
    <div className="space-y-3">
      <dl className="grid grid-cols-2 gap-2 text-sm">
        <div>
          <dt className="text-xs text-muted-foreground">Total cost</dt>
          <dd className="font-semibold tabular-nums">{costText(run, currency)}</dd>
        </div>
        <div>
          <dt className="text-xs text-muted-foreground">Time taken</dt>
          <dd className="tabular-nums">{formatDuration(run.duration_ms ?? null)}</dd>
        </div>
      </dl>
      <Breakdown run={run} currency={currency} />
      <Link href={usageHref} className="inline-flex items-center gap-1 text-sm font-medium text-primary hover:underline">
        See all usage <ArrowRight className="h-3.5 w-3.5" aria-hidden />
      </Link>
    </div>
  );
  return (
    <div className="rounded-lg border border-border p-3" data-testid="run-receipt">
      <div className="flex flex-wrap items-center justify-between gap-2 text-sm">
        <p className="flex min-w-0 items-center gap-1.5">
          <Receipt className="h-4 w-4 shrink-0 text-muted-foreground" aria-hidden />
          <span className="truncate text-muted-foreground">
            Last run{run.title ? ` “${run.title}”` : ""}
            {failed ? ` (${run.status})` : ""}:
          </span>{" "}
          <span className="font-semibold tabular-nums">{costText(run, currency)}</span>
        </p>
        {/* Wide screens: open in place. */}
        <button
          type="button"
          onClick={() => setOpen((o) => !o)}
          aria-expanded={open}
          className="hidden items-center gap-1 text-xs font-medium text-primary hover:underline sm:inline-flex"
        >
          {open ? "Hide breakdown" : "View breakdown"}
          <ChevronDown className={cn("h-3.5 w-3.5 transition-transform", open && "rotate-180")} aria-hidden />
        </button>
        {/* Phones: a bottom sheet. */}
        <button type="button" onClick={() => setSheet(true)} className="text-xs font-medium text-primary hover:underline sm:hidden">
          View breakdown
        </button>
      </div>
      {open && <div className="mt-3 hidden border-t border-border pt-3 sm:block">{summary}</div>}
      <Dialog.Root open={sheet} onOpenChange={setSheet}>
        <Dialog.Portal>
          <Dialog.Overlay className="fixed inset-0 z-50 bg-black/50" />
          <Dialog.Content className="fixed inset-x-0 bottom-0 z-50 max-h-[85vh] overflow-y-auto rounded-t-2xl border-t border-border bg-background p-4 pb-8 shadow-lg focus:outline-none">
            <div className="mx-auto mb-3 h-1 w-10 rounded-full bg-muted" aria-hidden />
            <div className="mb-3 flex items-center justify-between">
              <Dialog.Title className="text-base font-semibold">Run summary</Dialog.Title>
              <Dialog.Close className="rounded p-1 hover:bg-muted" aria-label="Close">
                <X className="h-4 w-4" />
              </Dialog.Close>
            </div>
            <Dialog.Description className="sr-only">What each AI model did in this run and what it cost.</Dialog.Description>
            {summary}
          </Dialog.Content>
        </Dialog.Portal>
      </Dialog.Root>
    </div>
  );
}
