"use client";

import { useState } from "react";
import {
  keepPreviousData,
  useMutation,
  useQuery,
  useQueryClient,
  type QueryKey,
} from "@tanstack/react-query";
import { toast } from "sonner";
import {
  bulkJobAction,
  clearCompletedJobs,
  getJob,
  getJobEvents,
  getJobSummary,
  jobAction,
  listJobs,
} from "@/lib/api/jobs";
import { apiErrorMessage } from "@/lib/api/client";
import type { Job, JobAction, JobFilters, JobPage, JobStatus } from "@/lib/types/job";

export const jobKeys = {
  all: ["jobs"] as const,
  lists: () => [...jobKeys.all, "list"] as const,
  list: (f: JobFilters) => [...jobKeys.lists(), f] as const,
  detail: (id: string) => [...jobKeys.all, "detail", id] as const,
  events: (id: string) => [...jobKeys.all, "events", id] as const,
  summary: () => [...jobKeys.all, "summary"] as const,
};

/** Poll fast while anything is moving, slowly otherwise; never in a hidden tab. */
const LIVE_MS = 3000;
const IDLE_MS = 15000;

function isMoving(j: Pick<Job, "status">): boolean {
  return j.status === "running" || j.status === "pending";
}

export function useJobs(filters: JobFilters) {
  return useQuery({
    queryKey: jobKeys.list(filters),
    queryFn: () => listJobs(filters),
    placeholderData: keepPreviousData,
    refetchInterval: (q) => {
      const d = q.state.data as JobPage | undefined;
      return d && ((d.counts.running ?? 0) + (d.counts.pending ?? 0) > 0 || d.data.some(isMoving)) ? LIVE_MS : IDLE_MS;
    },
    refetchIntervalInBackground: false,
  });
}

export function useJob(id: string | null) {
  return useQuery({
    queryKey: jobKeys.detail(id ?? ""),
    queryFn: () => getJob(id as string),
    enabled: Boolean(id),
    refetchInterval: (q) => (q.state.data && isMoving(q.state.data as Job) ? LIVE_MS : false),
    refetchIntervalInBackground: false,
    retry: false,
  });
}

export function useJobEvents(id: string | null, live: boolean) {
  return useQuery({
    queryKey: jobKeys.events(id ?? ""),
    queryFn: () => getJobEvents(id as string),
    enabled: Boolean(id),
    refetchInterval: live ? LIVE_MS : false,
    refetchIntervalInBackground: false,
  });
}

// ── Summary: the menu badge and the "your video is ready" toasts ──────────

// Finished jobs are asked for "since the last poll". The first poll starts
// from page load, so old finishes don't toast.
let summarySince: string | null = null;

export function useJobsSummary(enabled = true) {
  return useQuery({
    queryKey: jobKeys.summary(),
    queryFn: async () => {
      const started = new Date(Date.now() - 2000).toISOString();
      const since = summarySince ?? new Date(Date.now() - 1000).toISOString();
      const s = await getJobSummary(since);
      summarySince = started;
      return s;
    },
    enabled,
    refetchInterval: (q) => ((q.state.data?.running ?? 0) > 0 ? 5000 : 30000),
    refetchIntervalInBackground: false,
  });
}

// ── Actions ───────────────────────────────────────────────────────────────

/** How a job looks the moment the button is pressed. */
export function optimisticJob(job: Job, action: JobAction): Job {
  switch (action) {
    case "pause":
      return { ...job, control_requested: "pause", actions: job.actions.filter((a) => a !== "pause") };
    case "resume":
      return { ...job, status: "running", actions: ["stop", "delete"] };
    case "stop":
      return { ...job, status: "stopped", control_requested: null, actions: ["delete"] };
    default:
      return job;
  }
}

const DONE: Record<JobAction, string> = {
  pause: "Pausing — it stops at its next step and saves its progress.",
  resume: "Resumed from where it paused.",
  stop: "Task stopped.",
  retry: "Started again.",
  delete: "Task deleted.",
};

const FAILED: Record<JobAction, string> = {
  pause: "Couldn't pause the task",
  resume: "Couldn't resume the task",
  stop: "Couldn't stop the task",
  retry: "Couldn't retry the task",
  delete: "Couldn't delete the task",
};

type Snapshot = [QueryKey, unknown][];

function isPage(d: unknown): d is JobPage {
  return Boolean(d && typeof d === "object" && Array.isArray((d as JobPage).data));
}

function patchLists(
  qc: ReturnType<typeof useQueryClient>,
  fn: (j: Job) => Job | null
): void {
  qc.setQueriesData({ queryKey: jobKeys.lists() }, (old: unknown) => {
    if (!isPage(old)) return old;
    const data: Job[] = [];
    let removed = 0;
    for (const j of old.data) {
      const n = fn(j);
      if (n) data.push(n);
      else removed++;
    }
    return { ...old, data, total: Math.max(0, old.total - removed) };
  });
}

/**
 * Pause / resume / stop / retry / delete, one at a time or in bulk. The list
 * changes at once and changes back if the server refuses; `isPending` names
 * the jobs with a request in flight so their buttons show a spinner.
 */
export function useJobActions() {
  const qc = useQueryClient();
  const [pending, setPending] = useState<Set<string>>(() => new Set());
  const mark = (ids: string[], on: boolean) =>
    setPending((prev) => {
      const next = new Set(prev);
      for (const id of ids) {
        if (on) next.add(id);
        else next.delete(id);
      }
      return next;
    });

  const snapshot = async (): Promise<Snapshot> => {
    await qc.cancelQueries({ queryKey: jobKeys.lists() });
    return qc.getQueriesData({ queryKey: jobKeys.lists() });
  };
  const restore = (s: Snapshot | undefined) => {
    for (const [key, data] of s ?? []) qc.setQueryData(key, data);
  };
  const refresh = () => {
    void qc.invalidateQueries({ queryKey: jobKeys.all });
  };

  const one = useMutation<Job | null, unknown, { job: Job; action: JobAction }, Snapshot>({
    mutationFn: ({ job, action }) => jobAction(job.id, action),
    onMutate: async ({ job, action }) => {
      mark([job.id], true);
      const snap = await snapshot();
      patchLists(qc, (j) => (j.id !== job.id ? j : action === "delete" ? null : optimisticJob(j, action)));
      return snap;
    },
    onError: (err, { job, action }, snap) => {
      restore(snap);
      toast.error(`${FAILED[action]}: ${apiErrorMessage(err, "please try again")}`);
      mark([job.id], false);
    },
    onSuccess: (updated, { job, action }) => {
      if (updated && action !== "retry") {
        patchLists(qc, (j) => (j.id === updated.id ? updated : j));
        qc.setQueryData(jobKeys.detail(updated.id), updated);
      }
      toast.success(DONE[action]);
      mark([job.id], false);
    },
    onSettled: refresh,
  });

  const bulk = useMutation<
    { succeeded: number; failed: number },
    unknown,
    { ids: string[]; action: Exclude<JobAction, "retry"> },
    Snapshot
  >({
    mutationFn: ({ ids, action }) => bulkJobAction(action, ids),
    onMutate: async ({ ids, action }) => {
      mark(ids, true);
      const snap = await snapshot();
      const set = new Set(ids);
      patchLists(qc, (j) =>
        !set.has(j.id) || !j.actions.includes(action) ? j : action === "delete" ? null : optimisticJob(j, action)
      );
      return snap;
    },
    onError: (err, { ids }, snap) => {
      restore(snap);
      toast.error(`That didn't work: ${apiErrorMessage(err, "please try again")}`);
      mark(ids, false);
    },
    onSuccess: (res, { ids, action }) => {
      const verb = { pause: "Pausing", resume: "Resumed", stop: "Stopped", delete: "Deleted" }[action];
      if (res.failed === 0) toast.success(`${verb} ${res.succeeded} ${res.succeeded === 1 ? "task" : "tasks"}.`);
      else
        toast.warning(
          `${verb} ${res.succeeded} of ${ids.length}. ${res.failed} couldn't be changed — they may have finished already.`
        );
      mark(ids, false);
    },
    onSettled: refresh,
  });

  const clear = useMutation({
    mutationFn: clearCompletedJobs,
    onMutate: async () => {
      const snap = await snapshot();
      patchLists(qc, (j) => (j.status === "completed" ? null : j));
      return snap;
    },
    onError: (err, _v, snap) => {
      restore(snap as Snapshot);
      toast.error(`Couldn't clear completed tasks: ${apiErrorMessage(err, "please try again")}`);
    },
    onSuccess: (res) => toast.success(`Cleared ${res.deleted} completed ${res.deleted === 1 ? "task" : "tasks"}.`),
    onSettled: refresh,
  });

  return {
    run: (job: Job, action: JobAction) => one.mutate({ job, action }),
    bulk: (ids: string[], action: Exclude<JobAction, "retry">) => bulk.mutate({ ids, action }),
    clearCompleted: () => clear.mutate(),
    clearing: clear.isPending,
    isPending: (id: string) => pending.has(id),
  };
}

export const ACTIVE_STATUSES: JobStatus[] = ["pending", "running", "paused"];
