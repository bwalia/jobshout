"use client";

import Link from "next/link";
import * as Dialog from "@radix-ui/react-dialog";
import { ExternalLink, X } from "lucide-react";
import type { UsageCall, UsageScope } from "@/lib/api/usage";
import { useUsageContext, useUsageEvent } from "@/lib/hooks/useUsage";
import { formatPick, formatUnitPrice, type Currency } from "@/lib/money";
import {
  COST_SOURCE_LABEL,
  formatDuration,
  formatUnits,
  friendlyDateTime,
  modelLabel,
  modelTypeLabel,
} from "@/lib/usage/format";
import { cn } from "@/lib/utils/cn";
import { FeatureLabel, ProviderBadge, Skeleton, StatusBadge } from "./shared";

function Row({ label, children }: { label: string; children: React.ReactNode }) {
  return (
    <div className="flex justify-between gap-4 py-1.5 text-sm">
      <dt className="text-muted-foreground">{label}</dt>
      <dd className="text-right font-medium">{children}</dd>
    </div>
  );
}

function tokens(n: number | null | undefined): string {
  return n == null ? "—" : n.toLocaleString("en-GB");
}

function CallCard({ c, currency, showCost, fx }: { c: UsageCall; currency: Currency; showCost: boolean; fx: number }) {
  const hasTokens = c.input_tokens != null || c.output_tokens != null;
  return (
    <li className="rounded-lg border border-border p-3">
      <div className="flex flex-wrap items-center justify-between gap-2">
        <span className="flex min-w-0 items-center gap-2">
          <ProviderBadge provider={c.provider} />
          <span className="truncate font-semibold">{modelLabel(c.model, c.provider)}</span>
        </span>
        <span className="text-xs text-muted-foreground">
          {modelTypeLabel(c.model_type)}
          {c.stage ? ` · ${c.stage.replace(/_/g, " ")}` : ""}
        </span>
      </div>
      <dl className="mt-2 divide-y divide-border">
        {hasTokens ? (
          <>
            <Row label="Input tokens">
              {tokens(c.input_tokens)}
              {c.cached_tokens ? <span className="font-normal text-muted-foreground"> ({tokens(c.cached_tokens)} cached)</span> : null}
            </Row>
            <Row label="Output tokens">{tokens(c.output_tokens)}</Row>
          </>
        ) : (
          <Row label="Used">{formatUnits(c.units, c.unit_type, c.model_type)}</Row>
        )}
        {showCost && (
          <>
            {hasTokens && c.input_price_per_m != null && (
              <Row label="Unit price">
                {formatUnitPrice(c.input_price_per_m, currency, fx)} in · {formatUnitPrice(c.output_price_per_m ?? 0, currency, fx)} out
                <span className="font-normal text-muted-foreground"> per 1M tokens</span>
              </Row>
            )}
            {!hasTokens && c.unit_price != null && (
              <Row label="Unit price">
                {formatUnitPrice(c.unit_price, currency, fx)}
                <span className="font-normal text-muted-foreground"> per {c.unit_type || "unit"}</span>
              </Row>
            )}
            <Row label="Cost">
              <span className={cn(c.cost_source === "missing" && "text-amber-800 dark:text-amber-300")}>
                {c.cost_source === "missing" ? "Unknown" : formatPick(c.cost, currency)}
              </span>
              <span className="block text-xs font-normal text-muted-foreground">
                {COST_SOURCE_LABEL[c.cost_source] ?? c.cost_source}
              </span>
            </Row>
          </>
        )}
        <Row label="Took">{formatDuration(c.latency_ms)}</Row>
        <Row label="Result">
          <StatusBadge status={c.status} />
        </Row>
        {c.key_source === "customer" && <Row label="Paid with">Your own API key</Row>}
      </dl>
    </li>
  );
}

/** Side panel with everything about one event and each AI call it made. */
export function EventDetails({
  id,
  scope,
  currency,
  showCost,
  onClose,
}: {
  id: string | null;
  scope: UsageScope;
  currency: Currency;
  showCost: boolean;
  onClose: () => void;
}) {
  const { data: e, isLoading, isError } = useUsageEvent(id, scope);
  const { data: ctx } = useUsageContext();
  const fx = ctx?.fx_usd_gbp ?? 0;

  return (
    <Dialog.Root open={!!id} onOpenChange={(open) => !open && onClose()}>
      <Dialog.Portal>
        <Dialog.Overlay className="fixed inset-0 z-50 bg-black/40" />
        <Dialog.Content
          className="fixed inset-y-0 right-0 z-50 flex w-full max-w-lg flex-col border-l border-border bg-background shadow-xl focus:outline-none"
          data-testid="usage-event-details"
          aria-describedby={undefined}
        >
          <div className="flex items-start justify-between gap-3 border-b border-border p-5">
            <div className="min-w-0">
              <Dialog.Title className="text-lg font-semibold leading-snug">
                {e ? e.description : "Activity details"}
              </Dialog.Title>
              {e && <p className="mt-0.5 text-sm text-muted-foreground">{friendlyDateTime(e.created_at)}</p>}
            </div>
            <Dialog.Close
              className="rounded-md p-1.5 text-muted-foreground hover:bg-secondary hover:text-foreground focus:outline-none focus-visible:ring-2 focus-visible:ring-ring"
              aria-label="Close details"
            >
              <X className="h-5 w-5" />
            </Dialog.Close>
          </div>

          <div className="flex-1 space-y-5 overflow-y-auto p-5">
            {isLoading ? (
              <div className="space-y-3" aria-busy="true">
                <Skeleton className="h-6 w-2/3" />
                <Skeleton className="h-32 w-full" />
                <Skeleton className="h-32 w-full" />
              </div>
            ) : isError || !e ? (
              <p className="text-sm text-muted-foreground">These details aren&apos;t available.</p>
            ) : (
              <>
                <dl className="divide-y divide-border rounded-lg border border-border px-3">
                  <Row label="Feature">
                    <FeatureLabel feature={e.feature} />
                  </Row>
                  {e.agent_name && <Row label="Agent">{e.agent_name}</Row>}
                  {e.resource_name && <Row label="Item">{e.resource_name}</Row>}
                  {e.user_name && <Row label="By">{e.user_name}</Row>}
                  <Row label="Status">
                    <StatusBadge status={e.status} />
                  </Row>
                  {e.quantity != null && <Row label="Amount">{formatUnits(e.quantity, e.unit)}</Row>}
                  <Row label="Duration">{formatDuration(e.duration_ms)}</Row>
                  {showCost && (
                    <Row label="Total AI cost">
                      {e.ai_calls === 0 ? "No AI used" : formatPick(e.cost, currency)}
                      {e.cost_unknown && (
                        <span className="block text-xs font-normal text-amber-800 dark:text-amber-300">
                          Some calls have no price, so the real total is higher.
                        </span>
                      )}
                    </Row>
                  )}
                </dl>

                {e.error && (
                  <div role="alert" className="rounded-lg border border-destructive/40 bg-destructive/5 p-3 text-sm text-destructive">
                    {e.error}
                  </div>
                )}

                {e.link && (
                  <Link
                    href={e.link}
                    className="inline-flex items-center gap-1.5 text-sm font-semibold text-primary hover:underline"
                    onClick={onClose}
                  >
                    <ExternalLink className="h-4 w-4" aria-hidden /> Open {e.resource_type === "video" ? "the video" : "the related item"}
                  </Link>
                )}

                <section aria-labelledby="usage-calls">
                  <h3 id="usage-calls" className="mb-2 text-sm font-semibold">
                    AI models used ({e.calls.length})
                  </h3>
                  {e.calls.length === 0 ? (
                    <p className="text-sm text-muted-foreground">No AI model was called for this.</p>
                  ) : (
                    <ul className="space-y-2">
                      {e.calls.map((c) => (
                        <CallCard key={c.id} c={c} currency={currency} showCost={showCost} fx={fx} />
                      ))}
                    </ul>
                  )}
                </section>
              </>
            )}
          </div>
        </Dialog.Content>
      </Dialog.Portal>
    </Dialog.Root>
  );
}
