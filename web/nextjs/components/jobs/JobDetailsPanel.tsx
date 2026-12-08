"use client";

import Link from "next/link";
import * as Dialog from "@radix-ui/react-dialog";
import { ExternalLink, Loader2, X } from "lucide-react";
import { JobActions } from "@/components/jobs/JobActions";
import { JobProgress, JobStatusBadge } from "@/components/jobs/JobRow";
import { useJob, useJobEvents } from "@/lib/hooks/useJobs";
import { JOB_STATUS, jobIcon, jobTiming, when } from "@/lib/jobs";
import { taskResultHref } from "@/lib/run-links";
import type { Job, JobAction } from "@/lib/types/job";

/** Input keys that are plumbing, not what the user asked for. */
const HIDDEN_INPUT = new Set(["agent_id", "project_id"]);

function inputRows(input: Job["input"]): [string, string][] {
  if (!input || typeof input !== "object") return [];
  const rows: [string, string][] = [];
  const add = (k: string, v: unknown) => {
    if (v === null || v === undefined || v === "") return;
    const label = k.replace(/_/g, " ").replace(/^\w/, (c) => c.toUpperCase());
    rows.push([label, typeof v === "string" ? v : JSON.stringify(v)]);
  };
  for (const [k, v] of Object.entries(input)) {
    if (HIDDEN_INPUT.has(k)) continue;
    if (k === "values" && v && typeof v === "object") {
      for (const [vk, vv] of Object.entries(v as Record<string, unknown>)) add(vk, vv);
    } else add(k, v);
  }
  return rows;
}

/**
 * Everything about one task: what was asked, its progress history, the error
 * if it failed, the result and its timestamps. Opens from the side.
 */
export function JobDetailsPanel({
  jobId,
  initial,
  onClose,
  pending,
  onAction,
}: {
  jobId: string | null;
  initial?: Job;
  onClose: () => void;
  pending: boolean;
  onAction: (job: Job, action: JobAction) => void;
}) {
  const { data: fetched, isError } = useJob(jobId);
  const job = fetched ?? initial;
  const live = job ? job.status === "running" || job.status === "pending" || job.status === "paused" : false;
  const { data: events, isLoading: eventsLoading } = useJobEvents(jobId, live);
  const Icon = job ? jobIcon(job.type) : null;
  const rows = job ? inputRows(job.input) : [];

  return (
    <Dialog.Root open={Boolean(jobId)} onOpenChange={(o) => !o && onClose()}>
      <Dialog.Portal>
        <Dialog.Overlay className="fixed inset-0 z-50 bg-black/40" />
        <Dialog.Content
          className="fixed inset-y-0 right-0 z-50 flex w-full max-w-lg flex-col border-l border-border bg-background shadow-xl focus:outline-none"
          data-testid="job-details"
          aria-describedby={undefined}
        >
          <div className="flex items-start gap-3 border-b border-border p-4">
            {Icon && (
              <span className="flex h-10 w-10 shrink-0 items-center justify-center rounded-lg bg-secondary text-muted-foreground">
                <Icon className="h-5 w-5" aria-hidden />
              </span>
            )}
            <div className="min-w-0 flex-1">
              <Dialog.Title className="text-base font-semibold leading-snug">{job?.title ?? "Task"}</Dialog.Title>
              {job && (
                <p className="mt-0.5 text-xs text-muted-foreground">
                  From: {job.source || "JobShout"} · {jobTiming(job)}
                </p>
              )}
            </div>
            <Dialog.Close
              className="flex h-11 w-11 shrink-0 items-center justify-center rounded-lg text-muted-foreground hover:bg-secondary hover:text-foreground"
              aria-label="Close"
            >
              <X className="h-5 w-5" />
            </Dialog.Close>
          </div>

          <div className="flex-1 space-y-5 overflow-y-auto p-4">
            {!job && isError && <p className="text-sm text-muted-foreground">This task no longer exists.</p>}
            {!job && !isError && (
              <div className="flex items-center gap-2 text-sm text-muted-foreground">
                <Loader2 className="h-4 w-4 animate-spin" /> Loading…
              </div>
            )}
            {job && (
              <>
                <section className="space-y-2">
                  <JobStatusBadge job={job} />
                  <JobProgress job={job} />
                  <JobActions job={job} pending={pending} onAction={onAction} />
                </section>

                {job.status === "failed" && job.error_message && (
                  <section>
                    <h3 className="mb-1 text-xs font-semibold uppercase tracking-wide text-muted-foreground">What went wrong</h3>
                    <p className="whitespace-pre-wrap rounded-lg bg-destructive/5 p-3 text-sm text-destructive">
                      {job.error_message}
                    </p>
                  </section>
                )}

                {job.board_task_id && (
                  <Link
                    href={taskResultHref(job.board_task_id, job.run_kind === "task_run" ? job.run_id : null)}
                    className="inline-flex min-h-11 items-center gap-1.5 text-sm font-medium text-primary hover:underline"
                  >
                    <ExternalLink className="h-4 w-4" /> Open the board card and its run
                  </Link>
                )}

                {rows.length > 0 && (
                  <section>
                    <h3 className="mb-1 text-xs font-semibold uppercase tracking-wide text-muted-foreground">What you asked for</h3>
                    <dl className="divide-y divide-border rounded-lg border border-border text-sm">
                      {rows.map(([k, v]) => (
                        <div key={k} className="grid grid-cols-3 gap-2 px-3 py-2">
                          <dt className="text-muted-foreground">{k}</dt>
                          <dd className="col-span-2 whitespace-pre-wrap break-words">{v}</dd>
                        </div>
                      ))}
                    </dl>
                  </section>
                )}

                <section>
                  <h3 className="mb-1 text-xs font-semibold uppercase tracking-wide text-muted-foreground">History</h3>
                  {eventsLoading ? (
                    <div className="h-16 animate-pulse rounded-lg bg-secondary" />
                  ) : (events ?? []).length === 0 ? (
                    <p className="text-sm text-muted-foreground">Nothing recorded yet.</p>
                  ) : (
                    <ol className="space-y-2 border-l border-border pl-4">
                      {(events ?? []).map((e) => (
                        <li key={e.id} className="relative text-sm">
                          <span
                            className={`absolute -left-[21px] top-1.5 h-2.5 w-2.5 rounded-full ${
                              e.status ? JOB_STATUS[e.status].dot : "bg-muted-foreground/40"
                            }`}
                            aria-hidden
                          />
                          <p>
                            {e.message || (e.status ? JOB_STATUS[e.status].label : "Update")}
                            {e.progress != null && e.kind === "progress" ? ` (${e.progress}%)` : ""}
                          </p>
                          <p className="text-xs text-muted-foreground">
                            {when(e.created_at)}
                            {e.actor_name ? ` · ${e.actor_name}` : ""}
                          </p>
                        </li>
                      ))}
                    </ol>
                  )}
                </section>

                <section>
                  <h3 className="mb-1 text-xs font-semibold uppercase tracking-wide text-muted-foreground">Times</h3>
                  <dl className="grid grid-cols-2 gap-x-4 gap-y-1 text-sm">
                    {(
                      [
                        ["Created", job.created_at],
                        ["Started", job.started_at],
                        ["Paused", job.paused_at],
                        ["Stopped", job.stopped_at],
                        ["Finished", job.completed_at],
                      ] as const
                    )
                      .filter(([, v]) => Boolean(v))
                      .map(([k, v]) => (
                        <div key={k} className="contents">
                          <dt className="text-muted-foreground">{k}</dt>
                          <dd>{new Date(v as string).toLocaleString()}</dd>
                        </div>
                      ))}
                  </dl>
                  {job.usage_event_id && (
                    <Link href="/panel/usage" className="mt-2 inline-flex min-h-11 items-center text-sm text-primary hover:underline">
                      See its cost in Usage
                    </Link>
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
