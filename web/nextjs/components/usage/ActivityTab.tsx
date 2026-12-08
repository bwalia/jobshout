"use client";

import { useEffect, useMemo, useState } from "react";
import Link from "next/link";
import { ChevronLeft, ChevronRight, Clapperboard, Download, Loader2, Search } from "lucide-react";
import { toast } from "sonner";
import { downloadUsageCsv, type UsageEvent, type UsageEventFilters, type UsageQuery } from "@/lib/api/usage";
import { useUsageEvents, useUsageModels } from "@/lib/hooks/useUsage";
import { formatPick, type Currency } from "@/lib/money";
import { friendlyDateTime, modelLabel } from "@/lib/usage/format";
import { EmptyState, FeatureLabel, SelectField, Skeleton, StatusBadge } from "./shared";
import { EventDetails } from "./EventDetails";

const PAGE_SIZE = 25;

const STATUSES = [
  { value: "success", label: "Success" },
  { value: "failed", label: "Failed" },
  { value: "cancelled", label: "Cancelled" },
  { value: "running", label: "Running" },
];

function costText(e: UsageEvent, currency: Currency, showCost: boolean): string {
  if (!showCost) return e.ai_calls > 0 ? `${e.ai_calls} AI call${e.ai_calls === 1 ? "" : "s"}` : "—";
  if (e.ai_calls === 0) return "—";
  const text = formatPick(e.cost, currency);
  return e.cost_unknown ? `${text}+` : text;
}

function modelsText(e: UsageEvent): string {
  if (!e.models || e.models.length === 0) return "—";
  const first = modelLabel(e.models[0]);
  return e.models.length > 1 ? `${first} +${e.models.length - 1}` : first;
}

export function ActivityTab({
  query,
  currency,
  showCost,
  features,
  emptyAction,
  initialAgent,
}: {
  query: UsageQuery;
  currency: Currency;
  showCost: boolean;
  features: string[];
  emptyAction: { href: string; label: string };
  /** Opened from an agent's page: start filtered to that agent. */
  initialAgent?: string;
}) {
  const [filters, setFilters] = useState<UsageEventFilters>(() => (initialAgent ? { agent: initialAgent } : {}));
  const [searchText, setSearchText] = useState("");
  const [page, setPage] = useState(1);
  const [openId, setOpenId] = useState<string | null>(null);
  const [exporting, setExporting] = useState(false);

  // Debounced search.
  useEffect(() => {
    const t = setTimeout(() => {
      setFilters((f) => ({ ...f, search: searchText.trim() || undefined }));
      setPage(1);
    }, 300);
    return () => clearTimeout(t);
  }, [searchText]);

  // A new period or viewer starts from the first page.
  useEffect(() => setPage(1), [query.from, query.to, query.scope, query.user_id]);

  const events = useUsageEvents({ ...query, ...filters, page, limit: PAGE_SIZE });
  const models = useUsageModels(query);

  const modelOptions = useMemo(
    () =>
      (models.data?.models ?? [])
        .map((m) => ({ value: m.model, label: modelLabel(m.model, m.provider) }))
        .sort((a, b) => a.label.localeCompare(b.label)),
    [models.data]
  );
  const agentOptions = useMemo(() => {
    const opts = (models.data?.by_agent ?? []).map((a) => ({ value: a.agent, label: a.agent }));
    // An agent linked from its page may have no AI cost yet: still offer it.
    if (filters.agent && !opts.some((o) => o.value === filters.agent)) opts.push({ value: filters.agent, label: filters.agent });
    return opts.sort((a, b) => a.label.localeCompare(b.label));
  }, [models.data, filters.agent]);
  const featureOptions = useMemo(() => features.map((f) => ({ value: f, label: f })), [features]);

  const set = (k: keyof UsageEventFilters) => (v: string) => {
    setFilters((f) => ({ ...f, [k]: v || undefined }));
    setPage(1);
  };

  const data = events.data;
  const rows = data?.data ?? [];
  const total = data?.total ?? 0;
  const pages = Math.max(1, Math.ceil(total / PAGE_SIZE));
  const filtered = Object.values(filters).some(Boolean);

  const exportCsv = async () => {
    setExporting(true);
    try {
      await downloadUsageCsv({ ...query, ...filters });
    } catch {
      toast.error("Couldn't export your usage. Please try again.");
    } finally {
      setExporting(false);
    }
  };

  return (
    <div className="space-y-4">
      <div className="flex flex-wrap items-end gap-3">
        <label className="flex min-w-[14rem] flex-1 flex-col gap-1 text-xs font-medium text-muted-foreground">
          Search
          <span className="relative">
            <Search className="pointer-events-none absolute left-2.5 top-1/2 h-4 w-4 -translate-y-1/2 text-muted-foreground" aria-hidden />
            <input
              type="search"
              value={searchText}
              onChange={(e) => setSearchText(e.target.value)}
              placeholder="Search by name, feature or agent"
              className="h-9 w-full rounded-md border border-input bg-background pl-8 pr-2 text-sm text-foreground focus:outline-none focus:ring-2 focus:ring-ring"
            />
          </span>
        </label>
        <SelectField label="Feature" value={filters.feature ?? ""} onChange={set("feature")} options={featureOptions} allLabel="All features" />
        <SelectField label="Agent" value={filters.agent ?? ""} onChange={set("agent")} options={agentOptions} allLabel="All agents" />
        <SelectField label="Model" value={filters.model ?? ""} onChange={set("model")} options={modelOptions} allLabel="All models" />
        <SelectField label="Status" value={filters.status ?? ""} onChange={set("status")} options={STATUSES} allLabel="Any status" />
        <button
          type="button"
          onClick={exportCsv}
          disabled={exporting}
          className="inline-flex h-9 items-center gap-1.5 rounded-md border border-border bg-card px-3 text-sm font-medium hover:bg-secondary focus:outline-none focus-visible:ring-2 focus-visible:ring-ring disabled:opacity-60"
        >
          {exporting ? <Loader2 className="h-4 w-4 animate-spin" aria-hidden /> : <Download className="h-4 w-4" aria-hidden />}
          Export CSV
        </button>
      </div>

      {events.isLoading && !data ? (
        <div className="space-y-2" aria-busy="true" aria-label="Loading activity">
          {Array.from({ length: 6 }).map((_, i) => (
            <Skeleton key={i} className="h-12 w-full rounded-lg" />
          ))}
        </div>
      ) : events.isError ? (
        <EmptyState title="Couldn't load your activity" body="Please refresh the page or try again in a moment." />
      ) : rows.length === 0 ? (
        filtered ? (
          <EmptyState title="Nothing matches these filters" body="Try clearing a filter or widening the date range." />
        ) : (
          <EmptyState
            icon={Clapperboard}
            title="No activity yet. Try generating your first video!"
            body="Everything you do in JobShout (agent runs, videos, tasks) will show up here with its cost."
            action={
              <Link
                href={emptyAction.href}
                className="inline-flex h-9 items-center rounded-md bg-primary px-4 text-sm font-semibold text-primary-foreground hover:opacity-90"
              >
                {emptyAction.label}
              </Link>
            }
          />
        )
      ) : (
        <>
          {/* Desktop table */}
          <div className="hidden overflow-x-auto rounded-xl border border-border bg-card md:block">
            <table className="w-full text-left text-sm">
              <caption className="sr-only">Activity, newest first. Select an item to see its details.</caption>
              <thead className="border-b border-border bg-secondary/50 text-xs uppercase tracking-wide text-muted-foreground">
                <tr>
                  <th scope="col" className="px-4 py-2.5 font-semibold">Date &amp; time</th>
                  <th scope="col" className="px-4 py-2.5 font-semibold">Feature</th>
                  <th scope="col" className="px-4 py-2.5 font-semibold">What happened</th>
                  <th scope="col" className="px-4 py-2.5 font-semibold">Model used</th>
                  <th scope="col" className="px-4 py-2.5 text-right font-semibold">{showCost ? "Cost" : "AI calls"}</th>
                  <th scope="col" className="px-4 py-2.5 font-semibold">Status</th>
                </tr>
              </thead>
              <tbody className="divide-y divide-border">
                {rows.map((e) => (
                  <tr
                    key={e.id}
                    onClick={() => setOpenId(e.id)}
                    className="cursor-pointer hover:bg-secondary/40"
                    data-testid="usage-event-row"
                  >
                    <td className="whitespace-nowrap px-4 py-3 text-muted-foreground">{friendlyDateTime(e.created_at)}</td>
                    <td className="px-4 py-3">
                      <FeatureLabel feature={e.feature} className="max-w-[11rem]" />
                    </td>
                    <td className="max-w-[28rem] px-4 py-3">
                      <button
                        type="button"
                        onClick={(ev) => {
                          ev.stopPropagation();
                          setOpenId(e.id);
                        }}
                        className="text-left font-medium text-foreground hover:underline focus:outline-none focus-visible:ring-2 focus-visible:ring-ring"
                      >
                        {e.description}
                      </button>
                      {e.user_name && query.scope !== "me" && (
                        <span className="block text-xs text-muted-foreground">by {e.user_name}</span>
                      )}
                    </td>
                    <td className="whitespace-nowrap px-4 py-3 text-muted-foreground">{modelsText(e)}</td>
                    <td className="whitespace-nowrap px-4 py-3 text-right tabular-nums">{costText(e, currency, showCost)}</td>
                    <td className="px-4 py-3">
                      <StatusBadge status={e.status} />
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>

          {/* Mobile cards */}
          <ul className="space-y-2 md:hidden">
            {rows.map((e) => (
              <li key={e.id}>
                <button
                  type="button"
                  onClick={() => setOpenId(e.id)}
                  className="w-full rounded-xl border border-border bg-card p-4 text-left focus:outline-none focus-visible:ring-2 focus-visible:ring-ring"
                  data-testid="usage-event-card"
                >
                  <div className="flex items-start justify-between gap-2">
                    <FeatureLabel feature={e.feature} className="text-sm font-medium" />
                    <StatusBadge status={e.status} />
                  </div>
                  <p className="mt-1.5 text-sm font-medium">{e.description}</p>
                  <div className="mt-2 flex flex-wrap justify-between gap-2 text-xs text-muted-foreground">
                    <span>{friendlyDateTime(e.created_at)}</span>
                    <span>{modelsText(e)}</span>
                    <span className="tabular-nums font-medium text-foreground">{costText(e, currency, showCost)}</span>
                  </div>
                </button>
              </li>
            ))}
          </ul>

          <nav className="flex flex-wrap items-center justify-between gap-2 text-sm" aria-label="Activity pages">
            <span className="text-muted-foreground">
              Showing {(page - 1) * PAGE_SIZE + 1}–{Math.min(page * PAGE_SIZE, total)} of {total.toLocaleString("en-GB")}
              {events.isFetching && <Loader2 className="ml-2 inline h-3.5 w-3.5 animate-spin" aria-label="Updating" />}
            </span>
            <span className="flex gap-1.5">
              <button
                type="button"
                onClick={() => setPage((p) => Math.max(1, p - 1))}
                disabled={page <= 1}
                className="inline-flex h-9 items-center gap-1 rounded-md border border-border px-3 font-medium hover:bg-secondary disabled:opacity-50"
              >
                <ChevronLeft className="h-4 w-4" aria-hidden /> Newer
              </button>
              <button
                type="button"
                onClick={() => setPage((p) => Math.min(pages, p + 1))}
                disabled={page >= pages}
                className="inline-flex h-9 items-center gap-1 rounded-md border border-border px-3 font-medium hover:bg-secondary disabled:opacity-50"
              >
                Older <ChevronRight className="h-4 w-4" aria-hidden />
              </button>
            </span>
          </nav>
        </>
      )}

      <EventDetails id={openId} scope={query.scope} currency={currency} showCost={showCost} onClose={() => setOpenId(null)} />
    </div>
  );
}
