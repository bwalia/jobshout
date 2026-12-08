"use client";

import { useMemo } from "react";
import {
  Bar,
  BarChart,
  CartesianGrid,
  Cell,
  Legend,
  ResponsiveContainer,
  Tooltip,
  XAxis,
  YAxis,
} from "recharts";
import type { CostBucket, ModelUsage, UsageBucket, UsageGroupBy, UsageSummary } from "@/lib/api/usage";
import { formatMoney, formatMoneyAxis, pick, type Currency } from "@/lib/money";
import { bucketLabel, modelLabel } from "@/lib/usage/format";
import { Card, Skeleton, seriesColor } from "./shared";

const AXIS = { fontSize: 12, fill: "hsl(var(--muted-foreground))" };
/** Models drawn on their own; the rest are summed as "Other". */
const TOP_MODELS = 6;

function TooltipBox({ title, rows }: { title: string; rows: { label: string; value: string; color?: string }[] }) {
  return (
    <div className="rounded-lg border border-border bg-card px-3 py-2 text-sm shadow-lg">
      <p className="mb-1 font-semibold">{title}</p>
      <ul className="space-y-0.5">
        {rows.map((r) => (
          <li key={r.label} className="flex items-center justify-between gap-4">
            <span className="flex items-center gap-1.5 text-muted-foreground">
              {r.color && <span className="h-2.5 w-2.5 rounded-sm" style={{ background: r.color }} aria-hidden />}
              {r.label}
            </span>
            <span className="tabular-nums font-medium">{r.value}</span>
          </li>
        ))}
      </ul>
    </div>
  );
}

function ChartSkeleton() {
  return <Skeleton className="h-[260px] w-full rounded-lg" />;
}

function NoData({ text }: { text: string }) {
  return <p className="flex h-[200px] items-center justify-center text-sm text-muted-foreground">{text}</p>;
}

export function UsageOverTime({ buckets, groupBy, loading }: { buckets?: UsageBucket[]; groupBy: UsageGroupBy; loading: boolean }) {
  const data = useMemo(
    () =>
      (buckets ?? []).map((b) => ({
        label: bucketLabel(b.start, groupBy),
        succeeded: Math.max(0, b.actions - b.failed),
        failed: b.failed,
        total: b.actions,
      })),
    [buckets, groupBy]
  );
  return (
    <Card title="Usage over time" id="usage-over-time">
      {loading && !buckets ? (
        <ChartSkeleton />
      ) : data.length === 0 ? (
        <NoData text="No activity in this period." />
      ) : (
        <div role="img" aria-label={`Actions per ${groupBy}: ${data.map((d) => `${d.label} ${d.total}`).join(", ")}`}>
          <ResponsiveContainer width="100%" height={260}>
            <BarChart data={data} margin={{ top: 8, right: 8, left: -12, bottom: 0 }}>
              <CartesianGrid strokeDasharray="3 3" stroke="hsl(var(--border))" vertical={false} />
              <XAxis dataKey="label" tick={AXIS} axisLine={false} tickLine={false} minTickGap={16} />
              <YAxis tick={AXIS} axisLine={false} tickLine={false} allowDecimals={false} />
              <Tooltip
                cursor={{ fill: "hsl(var(--muted))" }}
                content={({ active, payload, label }) => {
                  if (!active || !payload?.length) return null;
                  const row = payload[0].payload as (typeof data)[number];
                  return (
                    <TooltipBox
                      title={String(label)}
                      rows={[
                        { label: "Actions", value: row.total.toLocaleString("en-GB") },
                        { label: "Failed", value: row.failed.toLocaleString("en-GB") },
                      ]}
                    />
                  );
                }}
              />
              <Bar dataKey="succeeded" name="Succeeded" stackId="a" fill="hsl(var(--primary))" radius={[0, 0, 0, 0]} />
              <Bar dataKey="failed" name="Failed" stackId="a" fill="hsl(var(--destructive))" radius={[3, 3, 0, 0]} />
            </BarChart>
          </ResponsiveContainer>
        </div>
      )}
    </Card>
  );
}

export function UsageByFeature({ summary, loading }: { summary?: UsageSummary; loading: boolean }) {
  const data = useMemo(
    () =>
      [...(summary?.by_feature ?? [])]
        .filter((f) => f.actions > 0)
        .sort((a, b) => b.actions - a.actions)
        .slice(0, 12)
        .map((f) => ({ feature: f.feature || "Other", actions: f.actions, failed: f.failed })),
    [summary]
  );
  return (
    <Card title="Usage by feature" id="usage-by-feature">
      {loading && !summary ? (
        <ChartSkeleton />
      ) : data.length === 0 ? (
        <NoData text="No activity in this period." />
      ) : (
        <div role="img" aria-label={`Actions by feature: ${data.map((d) => `${d.feature} ${d.actions}`).join(", ")}`}>
          <ResponsiveContainer width="100%" height={Math.max(160, data.length * 34 + 20)}>
            <BarChart data={data} layout="vertical" margin={{ top: 0, right: 16, left: 8, bottom: 0 }}>
              <CartesianGrid strokeDasharray="3 3" stroke="hsl(var(--border))" horizontal={false} />
              <XAxis type="number" tick={AXIS} axisLine={false} tickLine={false} allowDecimals={false} />
              <YAxis type="category" dataKey="feature" tick={AXIS} axisLine={false} tickLine={false} width={120} />
              <Tooltip
                cursor={{ fill: "hsl(var(--muted))" }}
                content={({ active, payload }) => {
                  if (!active || !payload?.length) return null;
                  const row = payload[0].payload as (typeof data)[number];
                  return (
                    <TooltipBox
                      title={row.feature}
                      rows={[
                        { label: "Actions", value: row.actions.toLocaleString("en-GB") },
                        { label: "Failed", value: row.failed.toLocaleString("en-GB") },
                      ]}
                    />
                  );
                }}
              />
              <Bar dataKey="actions" fill="hsl(var(--primary))" radius={[0, 3, 3, 0]} />
            </BarChart>
          </ResponsiveContainer>
        </div>
      )}
    </Card>
  );
}

export function CostOverTime({
  buckets,
  groupBy,
  currency,
  loading,
}: {
  buckets?: CostBucket[];
  groupBy: UsageGroupBy;
  currency: Currency;
  loading: boolean;
}) {
  const { data, series } = useMemo(() => {
    const totals = new Map<string, number>();
    for (const b of buckets ?? []) {
      for (const [model, m] of Object.entries(b.by_model ?? {})) {
        totals.set(model, (totals.get(model) ?? 0) + (pick(m, currency) ?? 0));
      }
    }
    const ranked = Array.from(totals.entries()).filter(([, v]) => v > 0).sort((a, b) => b[1] - a[1]);
    const top = ranked.slice(0, TOP_MODELS).map(([m]) => m);
    const hasOther = ranked.length > TOP_MODELS;
    const series = [...top, ...(hasOther ? ["__other"] : [])];
    const data = (buckets ?? []).map((b) => {
      const row: Record<string, number | string> = { label: bucketLabel(b.start, groupBy) };
      let other = 0;
      for (const [model, m] of Object.entries(b.by_model ?? {})) {
        const v = pick(m, currency) ?? 0;
        if (top.includes(model)) row[model] = v;
        else other += v;
      }
      if (hasOther) row.__other = other;
      row.__total = pick(b.total, currency) ?? 0;
      return row;
    });
    return { data, series };
  }, [buckets, currency, groupBy]);

  const name = (key: string) => (key === "__other" ? "Other models" : modelLabel(key));

  return (
    <Card title="AI cost over time" id="cost-over-time">
      {loading && !buckets ? (
        <ChartSkeleton />
      ) : series.length === 0 ? (
        <NoData text="No AI spend in this period." />
      ) : (
        <div role="img" aria-label={`AI cost per ${groupBy}, stacked by model`}>
          <ResponsiveContainer width="100%" height={280}>
            <BarChart data={data} margin={{ top: 8, right: 8, left: 0, bottom: 0 }}>
              <CartesianGrid strokeDasharray="3 3" stroke="hsl(var(--border))" vertical={false} />
              <XAxis dataKey="label" tick={AXIS} axisLine={false} tickLine={false} minTickGap={16} />
              <YAxis tick={AXIS} axisLine={false} tickLine={false} tickFormatter={(v: number) => formatMoneyAxis(v, currency)} width={56} />
              <Tooltip
                cursor={{ fill: "hsl(var(--muted))" }}
                content={({ active, payload, label }) => {
                  if (!active || !payload?.length) return null;
                  const row = payload[0].payload as Record<string, number>;
                  const rows = series
                    .filter((k) => (row[k] ?? 0) > 0)
                    .map((k) => ({
                      label: name(k),
                      value: formatMoney(row[k], currency),
                      color: seriesColor(series.indexOf(k)),
                    }));
                  rows.push({ label: "Total", value: formatMoney(row.__total ?? 0, currency), color: "" });
                  return <TooltipBox title={String(label)} rows={rows} />;
                }}
              />
              <Legend formatter={(v: string) => <span className="text-xs text-muted-foreground">{name(v)}</span>} />
              {series.map((k, i) => (
                <Bar key={k} dataKey={k} name={k} stackId="cost" fill={seriesColor(i)} />
              ))}
            </BarChart>
          </ResponsiveContainer>
        </div>
      )}
    </Card>
  );
}

export function CostByModel({ models, currency, loading }: { models?: ModelUsage[]; currency: Currency; loading: boolean }) {
  const data = useMemo(() => {
    const rows = (models ?? [])
      .map((m) => ({ key: `${m.provider}:${m.model}`, name: modelLabel(m.model, m.provider), cost: pick(m.cost, currency) ?? 0, calls: m.calls }))
      .filter((r) => r.cost > 0)
      .sort((a, b) => b.cost - a.cost);
    const total = rows.reduce((s, r) => s + r.cost, 0);
    return rows.slice(0, 10).map((r) => ({ ...r, share: total > 0 ? (r.cost / total) * 100 : 0 }));
  }, [models, currency]);
  return (
    <Card title="Cost split by model" id="cost-by-model">
      {loading && !models ? (
        <ChartSkeleton />
      ) : data.length === 0 ? (
        <NoData text="No AI spend in this period." />
      ) : (
        <div role="img" aria-label={`Cost by model: ${data.map((d) => `${d.name} ${formatMoney(d.cost, currency)}`).join(", ")}`}>
          <ResponsiveContainer width="100%" height={Math.max(160, data.length * 34 + 20)}>
            <BarChart data={data} layout="vertical" margin={{ top: 0, right: 16, left: 8, bottom: 0 }}>
              <CartesianGrid strokeDasharray="3 3" stroke="hsl(var(--border))" horizontal={false} />
              <XAxis type="number" tick={AXIS} axisLine={false} tickLine={false} tickFormatter={(v: number) => formatMoneyAxis(v, currency)} />
              <YAxis type="category" dataKey="name" tick={AXIS} axisLine={false} tickLine={false} width={150} />
              <Tooltip
                cursor={{ fill: "hsl(var(--muted))" }}
                content={({ active, payload }) => {
                  if (!active || !payload?.length) return null;
                  const row = payload[0].payload as (typeof data)[number];
                  return (
                    <TooltipBox
                      title={row.name}
                      rows={[
                        { label: "Cost", value: formatMoney(row.cost, currency) },
                        { label: "Share of spend", value: `${row.share.toFixed(1)}%` },
                        { label: "Calls", value: row.calls.toLocaleString("en-GB") },
                      ]}
                    />
                  );
                }}
              />
              <Bar dataKey="cost" radius={[0, 3, 3, 0]}>
                {data.map((d, i) => (
                  <Cell key={d.key} fill={seriesColor(i)} />
                ))}
              </Bar>
            </BarChart>
          </ResponsiveContainer>
        </div>
      )}
    </Card>
  );
}
