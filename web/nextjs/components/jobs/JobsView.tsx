"use client";

import { useEffect, useMemo, useState } from "react";
import { usePathname, useRouter, useSearchParams } from "next/navigation";
import { ChevronLeft, ChevronRight, Inbox, Pause, Search, Square, Trash2, X } from "lucide-react";
import { ConfirmDialog } from "@/components/jobs/JobActions";
import { JobDetailsPanel } from "@/components/jobs/JobDetailsPanel";
import { JobRow, JobRowSkeleton } from "@/components/jobs/JobRow";
import { useJobActions, useJobs } from "@/lib/hooks/useJobs";
import { JOB_STATUS, JOB_TABS } from "@/lib/jobs";
import { useAuthStore } from "@/lib/store/auth-store";
import type { Job, JobAction, JobStatus } from "@/lib/types/job";
import { boardHref } from "@/lib/run-links";
import { cn } from "@/lib/utils/cn";

const PAGE_SIZE = 25;

const BOARD_KEYS = ["task", "new", "failed", "group", "state", "priority", "agent", "project", "view"];
const BOARD_STATUSES = new Set(["backlog", "todo", "in_progress", "review", "done"]);

function isBoardLink(p: URLSearchParams): boolean {
  return BOARD_KEYS.some((k) => p.has(k)) || BOARD_STATUSES.has(p.get("status") ?? "");
}
type BulkAction = Exclude<JobAction, "retry" | "resume">;

const BULK_CONFIRM: Record<BulkAction, { title: string; body: string; cta: string } | null> = {
  pause: null,
  stop: {
    title: "Stop the selected tasks?",
    body: "They stop now and can't carry on from where they were. Are you sure? This can't be undone.",
    cta: "Stop tasks",
  },
  delete: {
    title: "Delete the selected tasks?",
    body: "They are removed from your Tasks list; any still working are stopped first. Are you sure? This can't be undone.",
    cta: "Delete tasks",
  },
};

/**
 * The Tasks menu: every piece of work you started anywhere in JobShout, live.
 * Filters live in the URL so a filtered view can be shared or bookmarked.
 */
export function JobsView() {
  const router = useRouter();
  const pathname = usePathname();
  const params = useSearchParams();
  const role = useAuthStore((s) => s.user?.role);
  const isAdmin = role === "admin" || role === "owner";

  const rawStatus = params.get("status") ?? "";
  const status = (rawStatus in JOB_STATUS ? rawStatus : "") as JobStatus | "";
  const source = params.get("source") ?? "";
  const from = params.get("from") ?? "";
  const to = params.get("to") ?? "";
  const q = params.get("q") ?? "";
  const page = Math.max(1, Number(params.get("page") ?? 1) || 1);
  const everyone = isAdmin && params.get("scope") === "all";
  const openJob = params.get("job");

  // The Kanban board moved to Projects. Links made for it (a board card,
  // ?new=1, a board column) still arrive here: send them on.
  const boardLink = isBoardLink(params);
  useEffect(() => {
    if (boardLink) router.replace(boardHref(new URLSearchParams(params.toString())));
  }, [boardLink, params, router]);

  const setParams = (patch: Record<string, string | null>) => {
    const next = new URLSearchParams(params.toString());
    for (const [k, v] of Object.entries(patch)) {
      if (v) next.set(k, v);
      else next.delete(k);
    }
    if (!("page" in patch)) next.delete("page");
    const s = next.toString();
    router.replace(s ? `${pathname}?${s}` : pathname, { scroll: false });
  };

  // Search box: type freely, the URL (and the request) follows after a pause.
  const [search, setSearch] = useState(q);
  useEffect(() => setSearch(q), [q]);
  useEffect(() => {
    if (search === q) return;
    const t = setTimeout(() => setParams({ q: search.trim() || null }), 300);
    return () => clearTimeout(t);
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [search]);

  const filters = useMemo(
    () => ({ status, source, search: q, from, to, page, limit: PAGE_SIZE, scope: everyone ? ("all" as const) : ("" as const) }),
    [status, source, q, from, to, page, everyone]
  );
  const { data, isLoading, isError, refetch } = useJobs(filters);
  const { run, bulk, clearCompleted, clearing, isPending } = useJobActions();

  const jobs = useMemo(() => data?.data ?? [], [data]);
  const counts = data?.counts ?? {};
  const [selected, setSelected] = useState<Set<string>>(() => new Set());
  // Drop selections that left the page.
  useEffect(() => {
    setSelected((prev) => {
      const ids = new Set(jobs.map((j) => j.id));
      const next = new Set(Array.from(prev).filter((id) => ids.has(id)));
      return next.size === prev.size ? prev : next;
    });
  }, [jobs]);
  const selectedJobs = jobs.filter((j) => selected.has(j.id));
  const can = (a: BulkAction) => selectedJobs.some((j) => j.actions.includes(a));
  const [confirmBulk, setConfirmBulk] = useState<BulkAction | null>(null);
  const [confirmClear, setConfirmClear] = useState(false);

  const doBulk = (a: BulkAction) => {
    const ids = selectedJobs.filter((j) => j.actions.includes(a)).map((j) => j.id);
    if (ids.length) bulk(ids, a);
    setSelected(new Set());
  };
  const requestBulk = (a: BulkAction) => (BULK_CONFIRM[a] ? setConfirmBulk(a) : doBulk(a));

  // Re-render every 30s so "Started 2 min ago" stays true between polls.
  const [, tick] = useState(0);
  useEffect(() => {
    const t = setInterval(() => tick((n) => n + 1), 30000);
    return () => clearInterval(t);
  }, []);

  const filtered = Boolean(q || source || from || to);
  const allChecked = jobs.length > 0 && jobs.every((j) => selected.has(j.id));
  const openInitial = jobs.find((j) => j.id === openJob);
  const onAction = (job: Job, action: JobAction) => run(job, action);

  return (
    <div className="flex h-full min-h-0 flex-col">
      {/* Tabs with counts */}
      <div className="border-b border-border px-4 sm:px-6">
        <div role="tablist" aria-label="Task status" className="-mb-px flex gap-1 overflow-x-auto">
          {JOB_TABS.map((t) => {
            const n = t.value ? counts[t.value] ?? 0 : counts.all ?? 0;
            const active = status === t.value;
            return (
              <button
                key={t.label}
                type="button"
                role="tab"
                aria-selected={active}
                onClick={() => setParams({ status: t.value || null })}
                className={cn(
                  "inline-flex min-h-11 shrink-0 items-center gap-1.5 border-b-2 px-3 text-sm font-medium transition-colors",
                  active ? "border-primary text-foreground" : "border-transparent text-muted-foreground hover:text-foreground"
                )}
              >
                {t.label}
                <span
                  className={cn(
                    "rounded-full px-1.5 text-xs tabular-nums",
                    active ? "bg-primary/15 text-primary" : "bg-secondary text-muted-foreground",
                    t.value === "running" && n > 0 && "bg-status-progress/15 text-status-progress"
                  )}
                >
                  {n}
                </span>
              </button>
            );
          })}
        </div>
      </div>

      {/* Search and filters */}
      <div className="flex flex-wrap items-end gap-2 px-4 py-3 sm:px-6">
        <label className="relative min-w-[12rem] flex-1">
          <span className="sr-only">Search tasks</span>
          <Search className="pointer-events-none absolute left-3 top-1/2 h-4 w-4 -translate-y-1/2 text-muted-foreground" />
          <input
            type="search"
            value={search}
            onChange={(e) => setSearch(e.target.value)}
            placeholder="Search tasks"
            className="h-11 w-full rounded-lg border border-border bg-background pl-9 pr-3 text-sm focus:outline-none focus:ring-2 focus:ring-ring"
          />
        </label>
        <label className="flex flex-col text-xs text-muted-foreground">
          Feature
          <select
            value={source}
            onChange={(e) => setParams({ source: e.target.value || null })}
            className="mt-0.5 h-11 rounded-lg border border-border bg-background px-2 text-sm text-foreground"
          >
            <option value="">All features</option>
            {(data?.sources ?? []).map((s) => (
              <option key={s} value={s}>
                {s}
              </option>
            ))}
          </select>
        </label>
        <label className="flex flex-col text-xs text-muted-foreground">
          From
          <input
            type="date"
            value={from}
            max={to || undefined}
            onChange={(e) => setParams({ from: e.target.value || null })}
            className="mt-0.5 h-11 rounded-lg border border-border bg-background px-2 text-sm text-foreground"
          />
        </label>
        <label className="flex flex-col text-xs text-muted-foreground">
          To
          <input
            type="date"
            value={to}
            min={from || undefined}
            onChange={(e) => setParams({ to: e.target.value || null })}
            className="mt-0.5 h-11 rounded-lg border border-border bg-background px-2 text-sm text-foreground"
          />
        </label>
        {isAdmin && (
          <div className="flex rounded-lg border border-border p-0.5" role="group" aria-label="Whose tasks">
            {[
              { v: false, label: "Mine" },
              { v: true, label: "Everyone" },
            ].map((o) => (
              <button
                key={o.label}
                type="button"
                aria-pressed={everyone === o.v}
                onClick={() => setParams({ scope: o.v ? "all" : null })}
                className={cn(
                  "min-h-10 rounded-md px-3 text-sm",
                  everyone === o.v ? "bg-secondary font-medium text-foreground" : "text-muted-foreground"
                )}
              >
                {o.label}
              </button>
            ))}
          </div>
        )}
        {filtered && (
          <button
            type="button"
            onClick={() => {
              setSearch("");
              setParams({ q: null, source: null, from: null, to: null });
            }}
            className="inline-flex min-h-11 items-center gap-1 rounded-lg px-3 text-sm text-muted-foreground hover:bg-secondary hover:text-foreground"
          >
            <X className="h-4 w-4" /> Clear filters
          </button>
        )}
      </div>

      {/* Bulk bar */}
      <div className="flex flex-wrap items-center gap-2 px-4 pb-2 sm:px-6">
        <label className="inline-flex min-h-11 cursor-pointer items-center gap-2 text-sm text-muted-foreground">
          <input
            type="checkbox"
            className="h-4 w-4 accent-primary"
            checked={allChecked}
            disabled={jobs.length === 0}
            onChange={(e) => setSelected(e.target.checked ? new Set(jobs.map((j) => j.id)) : new Set())}
            aria-label="Select all tasks on this page"
          />
          {selected.size > 0 ? `${selected.size} selected` : "Select all"}
        </label>
        {selected.size > 0 && (
          <>
            <BulkButton icon={<Pause className="h-4 w-4" />} label="Pause selected" disabled={!can("pause")} onClick={() => requestBulk("pause")} />
            <BulkButton icon={<Square className="h-4 w-4" />} label="Stop selected" disabled={!can("stop")} onClick={() => requestBulk("stop")} danger />
            <BulkButton icon={<Trash2 className="h-4 w-4" />} label="Delete selected" disabled={!can("delete")} onClick={() => requestBulk("delete")} danger />
          </>
        )}
        <div className="ml-auto" />
        {(counts.completed ?? 0) > 0 && !everyone && (
          <BulkButton
            icon={<Trash2 className="h-4 w-4" />}
            label={clearing ? "Clearing…" : "Clear completed"}
            disabled={clearing}
            onClick={() => setConfirmClear(true)}
          />
        )}
      </div>

      {/* The list */}
      <div className="min-h-0 flex-1 overflow-y-auto px-4 pb-6 sm:px-6" aria-live="polite" aria-busy={isLoading}>
        {isError && !data ? (
          <div className="rounded-xl border border-destructive/30 bg-destructive/5 p-6 text-sm">
            Couldn&apos;t load your tasks.{" "}
            <button type="button" className="font-medium text-primary underline" onClick={() => refetch()}>
              Try again
            </button>
          </div>
        ) : isLoading && !data ? (
          <ul className="space-y-3" aria-label="Loading tasks">
            {Array.from({ length: 5 }, (_, i) => (
              <JobRowSkeleton key={i} />
            ))}
          </ul>
        ) : jobs.length === 0 ? (
          <EmptyState filtered={filtered || Boolean(status)} />
        ) : (
          <ul className="space-y-3">
            {jobs.map((j) => (
              <JobRow
                key={j.id}
                job={j}
                selected={selected.has(j.id)}
                onSelect={(on) =>
                  setSelected((prev) => {
                    const next = new Set(prev);
                    if (on) next.add(j.id);
                    else next.delete(j.id);
                    return next;
                  })
                }
                onOpen={() => setParams({ job: j.id, page: String(page) })}
                pending={isPending(j.id)}
                onAction={onAction}
                showOwner={everyone}
              />
            ))}
          </ul>
        )}

        {data && data.total_pages > 1 && (
          <nav className="mt-4 flex items-center justify-between text-sm" aria-label="Pages">
            <button
              type="button"
              disabled={page <= 1}
              onClick={() => setParams({ page: String(page - 1) })}
              className="inline-flex min-h-11 items-center gap-1 rounded-lg px-3 hover:bg-secondary disabled:opacity-40"
            >
              <ChevronLeft className="h-4 w-4" /> Newer
            </button>
            <span className="text-muted-foreground">
              Page {page} of {data.total_pages}
            </span>
            <button
              type="button"
              disabled={page >= data.total_pages}
              onClick={() => setParams({ page: String(page + 1) })}
              className="inline-flex min-h-11 items-center gap-1 rounded-lg px-3 hover:bg-secondary disabled:opacity-40"
            >
              Older <ChevronRight className="h-4 w-4" />
            </button>
          </nav>
        )}
      </div>

      <JobDetailsPanel
        jobId={openJob}
        initial={openInitial}
        onClose={() => setParams({ job: null, page: page > 1 ? String(page) : null })}
        pending={openJob ? isPending(openJob) : false}
        onAction={onAction}
      />

      <ConfirmDialog
        open={confirmBulk !== null}
        title={confirmBulk ? BULK_CONFIRM[confirmBulk]?.title ?? "" : ""}
        subject={`${selected.size} ${selected.size === 1 ? "task" : "tasks"}`}
        body={confirmBulk ? BULK_CONFIRM[confirmBulk]?.body ?? "" : ""}
        cta={confirmBulk ? BULK_CONFIRM[confirmBulk]?.cta ?? "" : ""}
        onCancel={() => setConfirmBulk(null)}
        onConfirm={() => {
          if (confirmBulk) doBulk(confirmBulk);
          setConfirmBulk(null);
        }}
      />
      <ConfirmDialog
        open={confirmClear}
        title="Clear completed tasks?"
        body="Every completed task is removed from your list. Their results stay where they are. This can't be undone."
        cta="Clear completed"
        onCancel={() => setConfirmClear(false)}
        onConfirm={() => {
          clearCompleted();
          setConfirmClear(false);
        }}
      />

    </div>
  );
}

function BulkButton({
  icon,
  label,
  disabled,
  onClick,
  danger,
}: {
  icon: React.ReactNode;
  label: string;
  disabled?: boolean;
  onClick: () => void;
  danger?: boolean;
}) {
  return (
    <button
      type="button"
      disabled={disabled}
      onClick={onClick}
      className={cn(
        "inline-flex min-h-11 items-center gap-1.5 rounded-lg border border-border px-3 text-sm font-medium disabled:pointer-events-none disabled:opacity-40",
        danger ? "hover:border-destructive/40 hover:bg-destructive/10 hover:text-destructive" : "hover:bg-secondary"
      )}
    >
      {icon}
      {label}
    </button>
  );
}

function EmptyState({ filtered }: { filtered: boolean }) {
  return (
    <div className="flex flex-col items-center rounded-xl border border-dashed border-border px-6 py-14 text-center">
      <Inbox className="h-10 w-10 text-muted-foreground/60" aria-hidden />
      {filtered ? (
        <>
          <p className="mt-3 font-medium">No tasks match.</p>
          <p className="mt-1 text-sm text-muted-foreground">Try another tab, or clear the filters.</p>
        </>
      ) : (
        <>
          <p className="mt-3 font-medium">No tasks yet.</p>
          <p className="mt-1 max-w-sm text-sm text-muted-foreground">
            Anything you start in JobShout will appear here, with its progress and buttons to pause, stop or retry it.
          </p>
        </>
      )}
    </div>
  );
}
