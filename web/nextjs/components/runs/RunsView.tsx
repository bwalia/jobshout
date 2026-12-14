"use client";

import { useMemo } from "react";
import Link from "next/link";
import { usePathname, useRouter, useSearchParams } from "next/navigation";
import { Loader2, RotateCcw, Search, X } from "lucide-react";
import { agentHref } from "@/lib/agents/links";
import { useAgents } from "@/lib/hooks/useAgents";
import { useJobActions, useJobs } from "@/lib/hooks/useJobs";
import { JOB_STATUS, ago, jobResultLink } from "@/lib/jobs";
import { runsHubHref } from "@/lib/run-links";
import { useAuthStore } from "@/lib/store/auth-store";
import { cn } from "@/lib/utils/cn";
import type { Job, JobStatus } from "@/lib/types/job";

const STATUS_OPTS: { value: JobStatus | ""; label: string }[] = [
  { value: "", label: "Any status" },
  { value: "pending", label: "Pending" },
  { value: "running", label: "Running" },
  { value: "paused", label: "Paused" },
  { value: "completed", label: "Completed" },
  { value: "failed", label: "Failed" },
  { value: "stopped", label: "Stopped" },
];

/** Old links used task-run statuses; read them as the job status they became. */
const LEGACY_STATUS: Record<string, JobStatus> = { queued: "pending", awaiting_approval: "running" };

const PAGE_SIZE = 50;

const selectCls =
  "h-9 rounded-md border border-input bg-background px-2.5 text-sm focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring";

function shortError(msg?: string): string {
  if (!msg) return "";
  const one = msg.replace(/\s+/g, " ").trim();
  return one.length > 80 ? `${one.slice(0, 77)}…` : one;
}

function agentLabel(j: Job, names: Map<string, string>): string {
  if (j.agent_id && names.has(j.agent_id)) return names.get(j.agent_id)!;
  const fromInput = typeof j.input?.agent_name === "string" ? j.input.agent_name : "";
  return fromInput || j.source || "—";
}

/**
 * Every run in the org (yours, or everyone's for an admin): the jobs table,
 * the same records the Jobs page lists and the throughput chart counts.
 * Filters live in the URL so links from agent pages ("failures of this
 * agent") keep working.
 */
export function RunsView() {
  const router = useRouter();
  const pathname = usePathname();
  const params = useSearchParams();
  const role = useAuthStore((s) => s.user?.role);
  const isAdmin = role === "admin" || role === "owner";

  const q = params.get("q") ?? "";
  const agentFilter = params.get("agent") ?? "";
  const failedOnly = params.get("failed") === "1";
  const rawStatus = params.get("status") ?? "";
  const status: JobStatus | "" = failedOnly
    ? "failed"
    : rawStatus in JOB_STATUS
      ? (rawStatus as JobStatus)
      : LEGACY_STATUS[rawStatus] ?? "";

  const setParams = (patch: Record<string, string | null>) => {
    const next = new URLSearchParams(params.toString());
    for (const [k, v] of Object.entries(patch)) {
      if (v === null || v === "") next.delete(k);
      else next.set(k, v);
    }
    const qs = next.toString();
    router.replace(qs ? `${pathname}?${qs}` : pathname, { scroll: false });
  };

  const filters = useMemo(
    () => ({
      status,
      search: q.trim(),
      agent_id: agentFilter,
      limit: PAGE_SIZE,
      scope: isAdmin ? ("all" as const) : ("" as const),
    }),
    [status, q, agentFilter, isAdmin]
  );
  const { data, isLoading, isError, refetch } = useJobs(filters);
  const { run, isPending } = useJobActions();
  const { data: agentsResp } = useAgents({ per_page: 200 });

  const agents = useMemo(() => agentsResp?.data ?? [], [agentsResp]);
  const agentNames = useMemo(() => new Map(agents.map((a) => [a.id, a.name])), [agents]);
  const jobs = data?.data ?? [];
  const total = data?.total ?? 0;

  const filtered = Boolean(q || agentFilter || status);
  const clearFilters = () => setParams({ q: null, agent: null, status: null, failed: null });

  return (
    <div className="flex h-full min-h-0 flex-col">
      <div className="flex flex-wrap items-center gap-2 border-b border-border px-6 py-3">
        <div className="relative min-w-[12rem] flex-1">
          <Search className="pointer-events-none absolute left-2.5 top-1/2 h-4 w-4 -translate-y-1/2 text-muted-foreground" />
          <input
            type="search"
            value={q}
            onChange={(e) => setParams({ q: e.target.value || null })}
            placeholder="Search runs…"
            aria-label="Search runs"
            className="h-9 w-full rounded-md border border-input bg-background pl-9 pr-3 text-sm focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring"
          />
        </div>
        <select
          aria-label="Agent"
          value={agentFilter}
          onChange={(e) => setParams({ agent: e.target.value || null })}
          className={selectCls}
        >
          <option value="">Any agent</option>
          {agents.map((a) => (
            <option key={a.id} value={a.id}>
              {a.name}
            </option>
          ))}
        </select>
        <select
          aria-label="Status"
          value={status}
          onChange={(e) => {
            const v = e.target.value;
            if (v === "failed") setParams({ status: null, failed: "1" });
            else setParams({ status: v || null, failed: null });
          }}
          className={selectCls}
        >
          {STATUS_OPTS.map((o) => (
            <option key={o.value || "any"} value={o.value}>
              {o.label}
            </option>
          ))}
        </select>
        {filtered && (
          <button
            type="button"
            onClick={clearFilters}
            className="inline-flex h-9 items-center gap-1 rounded-md px-2 text-sm text-muted-foreground hover:text-foreground"
          >
            <X className="h-3.5 w-3.5" /> Clear
          </button>
        )}
        <Link href="/panel/usage" className="ml-auto text-xs font-medium text-primary hover:underline">
          Usage &amp; costs →
        </Link>
      </div>

      <div className="min-h-0 flex-1 overflow-auto p-4 scrollbar-thin">
        {isLoading ? (
          <div className="flex h-40 items-center justify-center text-sm text-muted-foreground">
            <Loader2 className="mr-2 h-4 w-4 animate-spin" /> Loading runs…
          </div>
        ) : isError ? (
          <p className="mt-10 text-center text-sm text-muted-foreground">
            Couldn&apos;t load runs.{" "}
            <button type="button" onClick={() => refetch()} className="font-medium text-primary hover:underline">
              Try again
            </button>
          </p>
        ) : jobs.length === 0 ? (
          <div className="mx-auto mt-10 max-w-md rounded-lg border border-dashed border-border p-8 text-center">
            <p className="text-sm text-muted-foreground">
              {filtered ? "No runs match these filters." : "No runs yet. Anything an agent runs appears here."}
            </p>
            <div className="mt-3 flex justify-center gap-2">
              {filtered ? (
                <button
                  type="button"
                  onClick={clearFilters}
                  className="inline-flex items-center rounded-md border border-border px-3 py-2 text-sm font-medium hover:bg-muted"
                >
                  Clear filters
                </button>
              ) : (
                <Link
                  href="/panel/agents"
                  className="inline-flex items-center rounded-md bg-primary px-3 py-2 text-sm font-semibold text-primary-foreground hover:opacity-90"
                >
                  Run an agent
                </Link>
              )}
            </div>
          </div>
        ) : (
          <div className="overflow-x-auto rounded-lg border border-border bg-card">
            <table className="w-full text-left text-sm">
              <thead className="border-b border-border bg-muted/40 text-xs uppercase tracking-wide text-muted-foreground">
                <tr>
                  <th scope="col" className="px-4 py-2.5 font-semibold">Status</th>
                  <th scope="col" className="px-4 py-2.5 font-semibold">Run</th>
                  <th scope="col" className="px-4 py-2.5 font-semibold">Agent</th>
                  <th scope="col" className="px-4 py-2.5 font-semibold">When</th>
                  <th scope="col" className="px-4 py-2.5 font-semibold">Actions</th>
                </tr>
              </thead>
              <tbody className="divide-y divide-border">
                {jobs.map((j) => (
                  <RunRow
                    key={j.id}
                    job={j}
                    agent={agentLabel(j, agentNames)}
                    busy={isPending(j.id)}
                    onRetry={() => run(j, "retry")}
                  />
                ))}
              </tbody>
            </table>
          </div>
        )}
        {data && (
          <p className="mt-3 text-xs text-muted-foreground">
            Showing {jobs.length} of {total} run{total === 1 ? "" : "s"}
            {status && ` · ${STATUS_OPTS.find((o) => o.value === status)?.label ?? status} only`}
            {" · "}
            {failedOnly ? (
              <Link href={runsHubHref({ agentId: agentFilter || null })} className="text-primary hover:underline">
                Show all
              </Link>
            ) : (
              <Link
                href={runsHubHref({ agentId: agentFilter || null, failed: true })}
                className="text-primary hover:underline"
              >
                Show failures only
              </Link>
            )}
          </p>
        )}
      </div>
    </div>
  );
}

function RunRow({ job, agent, busy, onRetry }: { job: Job; agent: string; busy: boolean; onRetry: () => void }) {
  const meta = JOB_STATUS[job.status];
  const link = jobResultLink(job);
  const href = link?.href ?? `/panel/tasks?job=${job.id}`;
  const err = job.status === "failed" ? shortError(job.error_message) : "";
  const at = job.completed_at ?? job.started_at ?? job.created_at;
  return (
    <tr className="hover:bg-muted/40" data-run-id={job.id}>
      <td className="px-4 py-2.5">
        <span className={cn("inline-flex rounded-full px-2 py-0.5 text-xs font-medium", meta.badge)}>{meta.label}</span>
        {err && (
          <p className="mt-0.5 max-w-[14rem] truncate text-xs text-destructive" title={job.error_message}>
            {err}
          </p>
        )}
      </td>
      <td className="max-w-[20rem] px-4 py-2.5">
        <Link
          href={href}
          target={link?.external ? "_blank" : undefined}
          rel={link?.external ? "noopener noreferrer" : undefined}
          className="block truncate font-medium hover:underline"
        >
          {job.title}
        </Link>
        <span className="text-xs text-muted-foreground">{job.source}</span>
      </td>
      <td className="px-4 py-2.5">
        {job.agent_id ? (
          <Link href={agentHref(job.agent_id)} className="hover:underline">
            {agent}
          </Link>
        ) : (
          agent
        )}
      </td>
      <td className="whitespace-nowrap px-4 py-2.5 text-muted-foreground" title={new Date(at).toLocaleString()}>
        {ago(at)}
      </td>
      <td className="px-4 py-2.5">
        <div className="flex items-center gap-2">
          <Link href={`/panel/tasks?job=${job.id}`} className="text-xs font-medium text-primary hover:underline">
            Details
          </Link>
          {job.actions.includes("retry") && (
            <button
              type="button"
              disabled={busy}
              onClick={onRetry}
              className="inline-flex items-center gap-1 text-xs font-medium text-muted-foreground hover:text-foreground disabled:opacity-50"
            >
              <RotateCcw className="h-3.5 w-3.5" aria-hidden /> Retry
            </button>
          )}
        </div>
      </td>
    </tr>
  );
}
