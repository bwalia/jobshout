"use client";

import { JobActions } from "@/components/jobs/JobActions";
import { JOB_STATUS, jobIcon, jobTiming } from "@/lib/jobs";
import type { Job, JobAction } from "@/lib/types/job";
import { cn } from "@/lib/utils/cn";

export function JobStatusBadge({ job }: { job: Job }) {
  const meta = JOB_STATUS[job.status];
  const pausing = job.status === "running" && job.control_requested === "pause";
  return (
    <span
      className={cn("inline-flex items-center gap-1.5 rounded-full px-2.5 py-0.5 text-xs font-semibold", meta.badge)}
      data-status={job.status}
    >
      <span className="relative flex h-2 w-2" aria-hidden>
        {job.status === "running" && (
          <span className={cn("absolute inline-flex h-full w-full animate-ping rounded-full opacity-60", meta.dot)} />
        )}
        <span className={cn("relative inline-flex h-2 w-2 rounded-full", meta.dot)} />
      </span>
      {pausing ? "Pausing…" : meta.label}
    </span>
  );
}

export function JobProgress({ job }: { job: Job }) {
  if (job.status !== "running" && job.status !== "paused") return null;
  const pct = job.progress;
  return (
    <div className="mt-2 space-y-1">
      <div
        className="h-2 w-full overflow-hidden rounded-full bg-secondary"
        role="progressbar"
        aria-label={`Progress of ${job.title}`}
        aria-valuemin={0}
        aria-valuemax={100}
        aria-valuenow={pct ?? undefined}
        aria-valuetext={pct == null ? job.progress_message || "Working" : `${pct}%`}
      >
        {pct == null ? (
          // No percentage known: a gentle moving bar, not a fake number.
          <div className={cn("h-full w-1/3 rounded-full bg-status-progress/60", job.status === "running" && "animate-pulse")} />
        ) : (
          <div
            className={cn(
              "h-full rounded-full transition-[width] duration-500",
              job.status === "paused" ? "bg-signal-warn" : "bg-status-progress"
            )}
            style={{ width: `${Math.max(2, pct)}%` }}
          />
        )}
      </div>
      <p className="flex justify-between gap-3 text-xs text-muted-foreground">
        <span className="truncate">{job.progress_message || (job.status === "paused" ? "Paused" : "Working…")}</span>
        {pct != null && <span className="shrink-0 tabular-nums">{pct}%</span>}
      </p>
    </div>
  );
}

/** One task as a card: icon, title, source, status, progress, time, buttons. */
export function JobRow({
  job,
  selected,
  onSelect,
  onOpen,
  pending,
  onAction,
  showOwner,
}: {
  job: Job;
  selected: boolean;
  onSelect: (on: boolean) => void;
  onOpen: () => void;
  pending: boolean;
  onAction: (job: Job, action: JobAction) => void;
  showOwner: boolean;
}) {
  const Icon = jobIcon(job.type);
  return (
    <li
      className={cn(
        "group rounded-xl border bg-card p-3 transition-colors sm:p-4",
        selected ? "border-primary/50 bg-primary/5" : "border-border hover:border-foreground/20"
      )}
      data-testid="job-row"
      data-job-id={job.id}
    >
      <div className="flex items-start gap-3">
        <label className="flex min-h-11 min-w-6 cursor-pointer items-start justify-center pt-1">
          <input
            type="checkbox"
            className="h-4 w-4 rounded border-border accent-primary"
            checked={selected}
            onChange={(e) => onSelect(e.target.checked)}
            aria-label={`Select ${job.title}`}
          />
        </label>
        <span className="mt-0.5 flex h-9 w-9 shrink-0 items-center justify-center rounded-lg bg-secondary text-muted-foreground">
          <Icon className="h-4 w-4" aria-hidden />
        </span>
        <div className="min-w-0 flex-1">
          <div className="flex flex-wrap items-start justify-between gap-x-3 gap-y-1">
            <button
              type="button"
              onClick={onOpen}
              className="min-w-0 text-left text-sm font-semibold leading-snug text-foreground hover:underline focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring sm:text-base"
            >
              {job.title}
            </button>
            <JobStatusBadge job={job} />
          </div>
          <p className="mt-0.5 text-xs text-muted-foreground">
            {job.source ? <>From: {job.source}</> : null}
            {showOwner && job.user_name ? <> · {job.user_name}</> : null}
            <span className="mx-1.5" aria-hidden>
              ·
            </span>
            {jobTiming(job)}
          </p>
          <JobProgress job={job} />
          {job.status === "failed" && job.error_message && (
            <p className="mt-2 line-clamp-2 rounded-md bg-destructive/5 px-2 py-1 text-xs text-destructive">
              {job.error_message}
            </p>
          )}
          <JobActions job={job} pending={pending} onAction={onAction} className="mt-3 hidden sm:flex" />
          <JobActions job={job} pending={pending} onAction={onAction} compact className="mt-3 sm:hidden" />
        </div>
      </div>
    </li>
  );
}

export function JobRowSkeleton() {
  return (
    <li className="rounded-xl border border-border bg-card p-4" aria-hidden>
      <div className="flex items-start gap-3">
        <div className="h-9 w-9 animate-pulse rounded-lg bg-secondary" />
        <div className="flex-1 space-y-2">
          <div className="h-4 w-2/3 animate-pulse rounded bg-secondary" />
          <div className="h-3 w-1/3 animate-pulse rounded bg-secondary" />
          <div className="h-2 w-full animate-pulse rounded bg-secondary" />
        </div>
      </div>
    </li>
  );
}
