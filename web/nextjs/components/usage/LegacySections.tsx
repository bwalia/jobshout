"use client";

import { useMemo } from "react";
import Link from "next/link";
import { AlertTriangle, Cpu, ExternalLink, Loader2, RotateCcw } from "lucide-react";
import { agentHref } from "@/lib/agents/links";
import { useAgents } from "@/lib/hooks/useAgents";
import { useRetryBlogRun } from "@/lib/hooks/useBlog";
import { useCreateTaskRun } from "@/lib/hooks/useTaskRuns";
import { useRunFailures, type RunFailure } from "@/lib/hooks/useRunFailures";
import { useBudgetAlerts, useBudgets } from "@/lib/hooks/useUsage";
import { formatMoney } from "@/lib/money";
import { runsHubHref, taskResultHref } from "@/lib/run-links";

function relative(at: string): string {
  const mins = Math.round((Date.now() - Date.parse(at)) / 60000);
  if (Number.isNaN(mins)) return "";
  if (mins < 60) return `${Math.max(mins, 1)}m ago`;
  const h = Math.round(mins / 60);
  return h < 24 ? `${h}h ago` : `${Math.round(h / 24)}d ago`;
}

// Budgets are set and enforced in USD.
const usd = (n: number) => formatMoney(n, "USD");

function FailureRow({ f, agentName }: { f: RunFailure; agentName?: string }) {
  const retryArticle = useRetryBlogRun();
  const createRun = useCreateTaskRun();
  const busy = retryArticle.isPending || createRun.isPending;
  const retry =
    f.kind === "article"
      ? () => retryArticle.mutate(f.runId)
      : f.kind === "task" && f.taskId
        ? () => createRun.mutate({ taskId: f.taskId as string, payload: {} })
        : undefined;
  const openHref =
    f.taskId && f.runId
      ? taskResultHref(f.taskId, f.runId)
      : f.taskId
        ? taskResultHref(f.taskId)
        : f.kind === "article"
          ? `/articles/${f.runId}`
          : f.agentId
            ? agentHref(f.agentId, "workspace")
            : undefined;

  return (
    <li className="flex flex-col gap-2 py-3 sm:flex-row sm:items-center sm:justify-between">
      <div className="min-w-0">
        <p className="truncate text-sm font-medium">
          {f.agentId ? (
            <Link href={agentHref(f.agentId)} className="hover:underline">
              {agentName ?? "Agent"}
            </Link>
          ) : (
            "Unassigned"
          )}
          <span className="text-muted-foreground"> · {f.title}</span>
        </p>
        <p className="mt-0.5 text-sm text-destructive">
          {f.error} <span className="text-xs text-muted-foreground">· {relative(f.at)}</span>
        </p>
      </div>
      <div className="flex shrink-0 flex-wrap gap-1.5">
        {retry && (
          <button
            type="button"
            onClick={retry}
            disabled={busy}
            className="inline-flex h-8 items-center gap-1 rounded-md bg-primary px-2.5 text-xs font-semibold text-primary-foreground hover:opacity-90 disabled:opacity-50"
          >
            {busy ? <Loader2 className="h-3.5 w-3.5 animate-spin" /> : <RotateCcw className="h-3.5 w-3.5" />}
            Retry
          </button>
        )}
        {f.agentId && (
          <Link
            href={agentHref(f.agentId, "models")}
            className="inline-flex h-8 items-center gap-1 rounded-md border border-border px-2.5 text-xs font-medium hover:bg-muted"
          >
            <Cpu className="h-3.5 w-3.5" /> Change model
          </Link>
        )}
        {openHref && (
          <Link
            href={openHref}
            className="inline-flex h-8 items-center gap-1 rounded-md border border-border px-2.5 text-xs font-medium hover:bg-muted"
          >
            <ExternalLink className="h-3.5 w-3.5" /> Open run
          </Link>
        )}
      </div>
    </li>
  );
}

/** Org budgets and the alerts they raised (shown only when there are any). */
export function BudgetsSection() {
  const budgets = useBudgets();
  const alerts = useBudgetAlerts();
  if ((budgets.data?.length ?? 0) === 0 && (alerts.data?.length ?? 0) === 0) return null;
  return (
    <section aria-labelledby="budgets" className="rounded-xl border border-border bg-card p-5">
      <h2 id="budgets" className="mb-3 text-base font-semibold">
        Budgets &amp; alerts
      </h2>
      {(budgets.data ?? []).length > 0 && (
        <ul className="mb-3 divide-y divide-border">
          {(budgets.data ?? []).map((b) => (
            <li key={b.id} className="flex justify-between gap-3 py-2 text-sm">
              <span className="capitalize">
                {b.period} budget{b.enabled ? "" : " (off)"}
              </span>
              <span className="tabular-nums text-muted-foreground">
                soft {b.soft_limit_usd != null ? usd(b.soft_limit_usd) : "—"} · hard{" "}
                {b.hard_limit_usd != null ? usd(b.hard_limit_usd) : "—"}
              </span>
            </li>
          ))}
        </ul>
      )}
      {(alerts.data ?? []).length > 0 ? (
        <ul className="divide-y divide-destructive/20">
          {(alerts.data ?? []).slice(0, 5).map((a) => (
            <li key={a.id} className="py-2 text-sm text-destructive">
              {a.alert_type.replace(/_/g, " ")}: spent {usd(a.spend_usd)} of {usd(a.limit_usd)} · {relative(a.triggered_at)}
            </li>
          ))}
        </ul>
      ) : (
        <p className="text-sm text-muted-foreground">No budget alerts recently.</p>
      )}
    </section>
  );
}

/** Failed runs from the last two weeks, with retry and debug links. */
export function FailuresSection() {
  const { failures, isLoading } = useRunFailures();
  const { data: agentsResp } = useAgents({ per_page: 100 });
  const names = useMemo(() => new Map((agentsResp?.data ?? []).map((a) => [a.id, a.name])), [agentsResp]);
  return (
    <section aria-labelledby="usage-failures" className="rounded-xl border border-destructive/40 bg-destructive/5 p-5">
      <div className="flex flex-wrap items-center justify-between gap-2">
        <h2 id="usage-failures" className="flex items-center gap-2 text-base font-semibold">
          <AlertTriangle className="h-4 w-4 text-destructive" aria-hidden />
          Failures &amp; debug
          {!isLoading && failures.length > 0 && (
            <span className="rounded-full bg-destructive px-2 py-0.5 text-xs font-bold text-destructive-foreground">
              {failures.length}
            </span>
          )}
        </h2>
        <Link href={runsHubHref({ failed: true })} className="text-xs font-medium text-primary hover:underline">
          All failed runs →
        </Link>
      </div>
      {isLoading ? (
        <p className="mt-3 text-sm text-muted-foreground">Loading failures…</p>
      ) : failures.length === 0 ? (
        <p className="mt-3 text-sm text-muted-foreground">No failed runs in the last two weeks.</p>
      ) : (
        <ul className="mt-1 divide-y divide-destructive/20">
          {failures.slice(0, 8).map((f) => (
            <FailureRow key={f.key} f={f} agentName={f.agentId ? names.get(f.agentId) : undefined} />
          ))}
        </ul>
      )}
    </section>
  );
}
