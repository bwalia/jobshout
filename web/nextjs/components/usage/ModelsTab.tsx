"use client";

import { useMemo, useState } from "react";
import { ArrowDown, ArrowUp, ArrowUpDown, ExternalLink } from "lucide-react";
import type { ModelUsage, UsageQuery } from "@/lib/api/usage";
import { useModelPrices, useUsageContext, useUsageModels } from "@/lib/hooks/useUsage";
import { formatPick, formatUnitPrice, pick, type Currency } from "@/lib/money";
import { formatUsageAmount, modelLabel, modelTypeLabel } from "@/lib/usage/format";
import { Card, EmptyState, FeatureLabel, ProviderBadge, Skeleton } from "./shared";

type SortKey = "model" | "type" | "calls" | "amount" | "cost" | "avg";

function SortHeader({
  label,
  k,
  sort,
  onSort,
  align = "left",
}: {
  label: string;
  k: SortKey;
  sort: { key: SortKey; dir: "asc" | "desc" };
  onSort: (k: SortKey) => void;
  align?: "left" | "right";
}) {
  const active = sort.key === k;
  const Icon = !active ? ArrowUpDown : sort.dir === "asc" ? ArrowUp : ArrowDown;
  return (
    <th
      scope="col"
      aria-sort={active ? (sort.dir === "asc" ? "ascending" : "descending") : "none"}
      className={align === "right" ? "px-4 py-2.5 text-right" : "px-4 py-2.5"}
    >
      <button
        type="button"
        onClick={() => onSort(k)}
        className="inline-flex items-center gap-1 font-semibold uppercase tracking-wide hover:text-foreground focus:outline-none focus-visible:ring-2 focus-visible:ring-ring"
      >
        {label}
        <Icon className="h-3.5 w-3.5" aria-hidden />
      </button>
    </th>
  );
}

function amountValue(m: ModelUsage): number {
  return m.input_tokens + m.output_tokens > 0 ? m.input_tokens + m.output_tokens : m.units;
}

function PricesList({ currency }: { currency: Currency }) {
  const [open, setOpen] = useState(false);
  const prices = useModelPrices(open);
  const { data: ctx } = useUsageContext();
  const fx = ctx?.fx_usd_gbp ?? 0;
  return (
    <details
      className="rounded-xl border border-border bg-card p-5"
      onToggle={(e) => setOpen((e.target as HTMLDetailsElement).open)}
    >
      <summary className="cursor-pointer text-base font-semibold focus:outline-none focus-visible:ring-2 focus-visible:ring-ring">
        Prices we use
        <span className="ml-2 text-sm font-normal text-muted-foreground">
          Each provider&apos;s list price. A call keeps the price in force when it ran.
        </span>
      </summary>
      <div className="mt-4">
        {prices.isLoading ? (
          <Skeleton className="h-40 w-full" />
        ) : (prices.data ?? []).length === 0 ? (
          <p className="text-sm text-muted-foreground">No prices loaded.</p>
        ) : (
          <div className="overflow-x-auto">
            <table className="w-full text-left text-sm">
              <thead className="text-xs uppercase tracking-wide text-muted-foreground">
                <tr>
                  <th scope="col" className="py-2 pr-4">Model</th>
                  <th scope="col" className="py-2 pr-4">Input / 1M</th>
                  <th scope="col" className="py-2 pr-4">Cached / 1M</th>
                  <th scope="col" className="py-2 pr-4">Output / 1M</th>
                  <th scope="col" className="py-2 pr-4">Per unit</th>
                  <th scope="col" className="py-2 pr-4">From</th>
                  <th scope="col" className="py-2">Source</th>
                </tr>
              </thead>
              <tbody className="divide-y divide-border">
                {(prices.data ?? []).map((p) => (
                  <tr key={`${p.provider}:${p.model}:${p.effective_from}`}>
                    <td className="py-2 pr-4">
                      <span className="flex items-center gap-2">
                        <ProviderBadge provider={p.provider} />
                        <span className="font-medium">{p.model === "*" ? "All models" : p.model}</span>
                      </span>
                    </td>
                    {p.self_hosted ? (
                      <td colSpan={4} className="py-2 pr-4 text-muted-foreground">
                        Self-hosted · no provider bill
                      </td>
                    ) : (
                      <>
                        <td className="tabular-nums py-2 pr-4">{p.input_per_m ? formatUnitPrice(p.input_per_m, currency, fx) : "—"}</td>
                        <td className="tabular-nums py-2 pr-4">{p.cached_input_per_m != null ? formatUnitPrice(p.cached_input_per_m, currency, fx) : "—"}</td>
                        <td className="tabular-nums py-2 pr-4">{p.output_per_m ? formatUnitPrice(p.output_per_m, currency, fx) : "—"}</td>
                        <td className="tabular-nums py-2 pr-4">
                          {p.unit_price ? `${formatUnitPrice(p.unit_price, currency, fx)} / ${p.unit_type || "unit"}` : "—"}
                        </td>
                      </>
                    )}
                    <td className="whitespace-nowrap py-2 pr-4 text-muted-foreground">
                      {new Date(p.effective_from).toLocaleDateString("en-GB", { day: "numeric", month: "short", year: "numeric" })}
                    </td>
                    <td className="py-2">
                      {p.source_url ? (
                        <a
                          href={p.source_url}
                          target="_blank"
                          rel="noopener noreferrer"
                          className="inline-flex items-center gap-1 text-primary hover:underline"
                        >
                          Pricing page <ExternalLink className="h-3.5 w-3.5" aria-hidden />
                          <span className="sr-only">(opens in a new tab)</span>
                        </a>
                      ) : (
                        "—"
                      )}
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
            {currency === "GBP" && fx > 0 && (
              <p className="mt-3 text-xs text-muted-foreground">
                Providers price in US dollars; shown here at today&apos;s rate of £{fx.toFixed(4)} per $1.
              </p>
            )}
          </div>
        )}
      </div>
    </details>
  );
}

export function ModelsTab({ query, currency, showCost }: { query: UsageQuery; currency: Currency; showCost: boolean }) {
  const report = useUsageModels(query);
  const [sort, setSort] = useState<{ key: SortKey; dir: "asc" | "desc" }>({ key: showCost ? "cost" : "calls", dir: "desc" });

  const onSort = (k: SortKey) =>
    setSort((s) => (s.key === k ? { key: k, dir: s.dir === "asc" ? "desc" : "asc" } : { key: k, dir: k === "model" || k === "type" ? "asc" : "desc" }));

  const models = report.data?.models;
  const totalCost = useMemo(() => (models ?? []).reduce((s, m) => s + (pick(m.cost, currency) ?? 0), 0), [models, currency]);

  const sorted = useMemo(() => {
    const val = (m: ModelUsage): number | string => {
      switch (sort.key) {
        case "model":
          return modelLabel(m.model, m.provider).toLowerCase();
        case "type":
          return m.model_type;
        case "calls":
          return m.calls;
        case "amount":
          return amountValue(m);
        case "avg":
          return pick(m.avg_cost, currency) ?? 0;
        default:
          return pick(m.cost, currency) ?? 0;
      }
    };
    return [...(models ?? [])].sort((a, b) => {
      const x = val(a);
      const y = val(b);
      const c = typeof x === "string" ? x.localeCompare(String(y)) : x - (y as number);
      return sort.dir === "asc" ? c : -c;
    });
  }, [models, sort, currency]);

  if (report.isLoading && !report.data) {
    return (
      <div className="space-y-3" aria-busy="true" aria-label="Loading models">
        <Skeleton className="h-64 w-full rounded-xl" />
        <Skeleton className="h-40 w-full rounded-xl" />
      </div>
    );
  }
  if (report.isError) {
    return <EmptyState title="Couldn't load model usage" body="Please refresh the page or try again in a moment." />;
  }

  const byFeature = [...(report.data?.by_feature ?? [])]
    .filter((f) => (pick(f.cost, currency) ?? 0) > 0)
    .sort((a, b) => (pick(b.cost, currency) ?? 0) - (pick(a.cost, currency) ?? 0));
  const byAgent = report.data?.by_agent ?? [];

  return (
    <div className="space-y-6">
      <Card title="AI models" id="models-table">
        {sorted.length === 0 ? (
          <p className="text-sm text-muted-foreground">No AI models were used in this period.</p>
        ) : (
          <div className="-mx-5 overflow-x-auto">
            <table className="w-full text-left text-sm" data-testid="usage-models-table">
              <thead className="border-b border-border text-xs text-muted-foreground">
                <tr>
                  <SortHeader label="Model" k="model" sort={sort} onSort={onSort} />
                  <SortHeader label="Type" k="type" sort={sort} onSort={onSort} />
                  <SortHeader label="Times used" k="calls" sort={sort} onSort={onSort} align="right" />
                  <SortHeader label="Tokens / units" k="amount" sort={sort} onSort={onSort} align="right" />
                  {showCost && <SortHeader label="Total cost" k="cost" sort={sort} onSort={onSort} align="right" />}
                  {showCost && <SortHeader label="Avg per use" k="avg" sort={sort} onSort={onSort} align="right" />}
                  {showCost && (
                    <th scope="col" className="px-4 py-2.5 font-semibold uppercase tracking-wide">
                      % of spend
                    </th>
                  )}
                </tr>
              </thead>
              <tbody className="divide-y divide-border">
                {sorted.map((m) => {
                  const cost = pick(m.cost, currency) ?? 0;
                  const share = totalCost > 0 ? (cost / totalCost) * 100 : 0;
                  return (
                    <tr key={`${m.provider}:${m.model}`}>
                      <td className="px-4 py-3">
                        <span className="flex flex-wrap items-center gap-2">
                          <ProviderBadge provider={m.provider} />
                          <span className="font-medium" title={m.model}>
                            {modelLabel(m.model, m.provider)}
                          </span>
                        </span>
                      </td>
                      <td className="px-4 py-3 text-muted-foreground">{modelTypeLabel(m.model_type)}</td>
                      <td className="tabular-nums px-4 py-3 text-right">
                        {m.calls.toLocaleString("en-GB")}
                        {m.failed > 0 && <span className="block text-xs text-muted-foreground">{m.failed} failed</span>}
                      </td>
                      <td className="tabular-nums whitespace-nowrap px-4 py-3 text-right">{formatUsageAmount(m)}</td>
                      {showCost && (
                        <td className="tabular-nums whitespace-nowrap px-4 py-3 text-right font-medium">
                          {m.self_hosted ? (
                            <span className="text-muted-foreground">Self-hosted</span>
                          ) : (
                            formatPick(m.cost, currency)
                          )}
                          {m.unpriced_calls > 0 && (
                            <span className="block text-xs font-normal text-amber-800 dark:text-amber-300">
                              {m.unpriced_calls} without a price
                            </span>
                          )}
                        </td>
                      )}
                      {showCost && (
                        <td className="tabular-nums whitespace-nowrap px-4 py-3 text-right">
                          {m.self_hosted ? "—" : formatPick(m.avg_cost, currency)}
                        </td>
                      )}
                      {showCost && (
                        <td className="px-4 py-3">
                          <div className="flex items-center gap-2">
                            <div
                              className="h-2 w-24 overflow-hidden rounded-full bg-secondary"
                              role="meter"
                              aria-label={`${modelLabel(m.model, m.provider)} share of spend`}
                              aria-valuemin={0}
                              aria-valuemax={100}
                              aria-valuenow={Math.round(share)}
                            >
                              <div className="h-full rounded-full bg-primary" style={{ width: `${share}%` }} />
                            </div>
                            <span className="tabular-nums w-12 text-right text-xs text-muted-foreground">{share.toFixed(1)}%</span>
                          </div>
                        </td>
                      )}
                    </tr>
                  );
                })}
              </tbody>
            </table>
          </div>
        )}
      </Card>

      {showCost && (
        <div className="grid gap-4 lg:grid-cols-2">
          <Card title="Cost by feature" id="cost-by-feature">
            {byFeature.length === 0 ? (
              <p className="text-sm text-muted-foreground">No AI spend in this period.</p>
            ) : (
              <ul className="divide-y divide-border">
                {byFeature.map((f) => (
                  <li key={f.feature} className="flex items-center justify-between gap-3 py-2.5 text-sm">
                    <FeatureLabel feature={f.feature} className="font-medium" />
                    <span className="tabular-nums shrink-0">{formatPick(f.cost, currency)}</span>
                  </li>
                ))}
              </ul>
            )}
          </Card>
          <Card title="Cost by agent" id="cost-by-agent">
            {byAgent.length === 0 ? (
              <p className="text-sm text-muted-foreground">No agent spend in this period.</p>
            ) : (
              <ul className="divide-y divide-border">
                {byAgent.map((a) => (
                  <li key={a.agent} className="flex items-center justify-between gap-3 py-2.5 text-sm">
                    <span className="truncate font-medium">{a.agent}</span>
                    <span className="tabular-nums shrink-0 text-muted-foreground">
                      <span className="font-medium text-foreground">{formatPick(a.cost, currency)}</span> · {a.runs.toLocaleString("en-GB")} run
                      {a.runs === 1 ? "" : "s"}
                    </span>
                  </li>
                ))}
              </ul>
            )}
          </Card>
        </div>
      )}

      {showCost && <PricesList currency={currency} />}
    </div>
  );
}
