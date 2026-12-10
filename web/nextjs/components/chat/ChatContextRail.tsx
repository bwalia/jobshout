"use client";

import { useMemo } from "react";
import Link from "next/link";
import { useAgentBoard } from "@/lib/hooks/useAgentBoard";
import { useAgents } from "@/lib/hooks/useAgents";
import { useJobs } from "@/lib/hooks/useJobs";
import { useTasks } from "@/lib/hooks/useTasks";
import type { ChatMessage, ChatResponse } from "@/lib/types/chat";
import type { Task, TaskRunStatus } from "@/lib/types/project";
import { BOARD_HREF, taskResultHref } from "@/lib/run-links";
import { cn } from "@/lib/utils/cn";
import type { Specialist } from "./specialists";

/**
 * The column beside the chat: what is in progress, the board's counts, how
 * many agents are free, and what this conversation has cost. The in-progress
 * list and the board's "In progress" count are one query, so the two can
 * never disagree.
 */

const SHOWN_TASKS = 5;
const secondary = "text-[#4b5563] dark:text-muted-foreground";

/** Board activities that mean an agent is working right now. */
const WORKING = new Set(["planning", "executing", "reviewing", "publishing"]);

export function ChatContextRail({
  messages,
  liveModel,
  specialists,
  onPickSpecialist,
  className,
}: {
  messages: ChatMessage[];
  /** Model the server is using right now, ahead of anything in the history. */
  liveModel?: string | null;
  /** Shown mid-chat as "Hand it to a specialist"; omit on the start page. */
  specialists?: Specialist[];
  onPickSpecialist?: (s: Specialist) => void;
  className?: string;
}) {
  const board = useAgentBoard();
  const agentsQuery = useAgents({ per_page: 100 });
  const inProgress = useTasks({ status: "in_progress", per_page: SHOWN_TASKS });
  // Only the totals are read for these two.
  const inReview = useTasks({ status: "review", per_page: 1 });
  const todo = useTasks({ status: "todo", per_page: 1 });
  const jobs = useJobs({ limit: 50 });

  const agentNames = useMemo(
    () => new Map((agentsQuery.data?.data ?? []).map((a) => [a.id, a.name])),
    [agentsQuery.data]
  );
  const progressByTask = useMemo(() => {
    const m = new Map<string, number>();
    for (const j of jobs.data?.data ?? []) {
      if (j.board_task_id && typeof j.progress === "number" && !m.has(j.board_task_id)) {
        m.set(j.board_task_id, j.progress);
      }
    }
    return m;
  }, [jobs.data]);

  const tasks = useMemo(() => inProgress.data?.data ?? [], [inProgress.data]);

  // Running agents: busy on the agent board, or assigned to a task whose run
  // is live — whichever source sees it first.
  const totalAgents = agentsQuery.data?.total ?? agentsQuery.data?.data.length ?? 0;
  const running = useMemo(() => {
    const ids = new Set<string>();
    for (const e of board.data ?? []) if (WORKING.has(e.activity)) ids.add(e.agent_id);
    for (const t of tasks) {
      if (t.assigned_agent_id && isLive(t.last_run_status)) ids.add(t.assigned_agent_id);
    }
    return ids.size;
  }, [board.data, tasks]);
  const free = Math.max(totalAgents - running, 0);

  const spend = useMemo(() => totals(messages), [messages]);
  const servingModel = liveModel ?? spend.model;
  const started = spend.turns > 0;

  return (
    <aside
      aria-label="Workspace context"
      className={cn(
        "flex shrink-0 flex-col gap-6 bg-[#efeee9] px-5 py-5 dark:bg-muted/40",
        className
      )}
    >
      <section aria-labelledby="rail-progress">
        <RailHeading id="rail-progress" title="In progress" href={BOARD_HREF} link="Open board →" />
        {inProgress.isLoading ? (
          <RailSkeleton rows={2} />
        ) : tasks.length === 0 ? (
          <p className={cn("text-sm", secondary)}>Nothing running right now.</p>
        ) : (
          <ul className="space-y-2">
            {tasks.map((t) => (
              <li key={t.id}>
                <TaskCard
                  task={t}
                  agent={t.assigned_agent_id ? agentNames.get(t.assigned_agent_id) : undefined}
                  progress={progressByTask.get(t.id)}
                />
              </li>
            ))}
          </ul>
        )}
      </section>

      <section aria-labelledby="rail-board">
        <RailHeading id="rail-board" title="Board" />
        <dl className="space-y-1.5">
          <Stat label="In progress" value={count(inProgress.data?.total)} />
          <Stat label="In review" value={count(inReview.data?.total)} />
          <Stat label="To do" value={count(todo.data?.total)} />
        </dl>
      </section>

      <section aria-labelledby="rail-agents">
        <RailHeading id="rail-agents" title="Agents" href="/panel/agents" link="View all →" />
        <p className="text-sm text-[#1f2937] dark:text-foreground">
          {agentsQuery.isLoading
            ? "…"
            : totalAgents === 0
              ? "No agents yet"
              : running === 0
                ? `All ${totalAgents} agent${totalAgents === 1 ? " is" : "s are"} free`
                : `${running} running · ${free} free`}
        </p>
      </section>

      <section aria-labelledby="rail-chat">
        <RailHeading id="rail-chat" title="This chat" />
        {started ? (
          <dl className="space-y-1.5">
            <Stat label="Turns" value={String(spend.turns)} />
            <Stat label="Tokens" value={spend.tokens > 0 ? spend.tokens.toLocaleString() : "—"} />
            <Stat label="Cost" value={spend.cost > 0 ? `$${spend.cost.toFixed(4)}` : "—"} />
            {servingModel ? <Stat label="Model" value={servingModel} /> : null}
          </dl>
        ) : (
          <p className={cn("text-sm", secondary)}>
            Turns, tokens and cost will show here after your first message.
          </p>
        )}
      </section>

      {specialists && specialists.length > 0 && onPickSpecialist ? (
        <section aria-labelledby="rail-hand">
          <RailHeading id="rail-hand" title="Hand it to a specialist" href="/panel/agents" link="View all →" />
          <ul className="space-y-1">
            {specialists.slice(0, 6).map((s) => (
              <li key={s.agent.id}>
                <button
                  type="button"
                  onClick={() => onPickSpecialist(s)}
                  className="flex w-full items-center gap-2.5 rounded-lg px-2 py-1.5 text-left hover:bg-white focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring dark:hover:bg-card"
                >
                  <span aria-hidden className={cn("flex h-7 w-7 shrink-0 items-center justify-center rounded-md text-sm", s.category.tile)}>
                    {s.category.emoji}
                  </span>
                  <span className="min-w-0 flex-1 truncate text-sm text-[#1f2937] dark:text-foreground">
                    {s.agent.name}
                  </span>
                </button>
              </li>
            ))}
          </ul>
        </section>
      ) : null}
    </aside>
  );
}

function isLive(s: TaskRunStatus | null | undefined): boolean {
  return s === "running" || s === "queued" || s === "awaiting_approval";
}

const STATUS: Record<string, { label: string; dot: string }> = {
  running: { label: "running", dot: "animate-chat-pulse bg-emerald-500" },
  queued: { label: "queued", dot: "bg-sky-500" },
  awaiting_approval: { label: "waiting for you", dot: "bg-amber-500" },
  paused: { label: "paused", dot: "bg-slate-400" },
  failed: { label: "failed", dot: "bg-red-500" },
};

function TaskCard({ task, agent, progress }: { task: Task; agent?: string; progress?: number }) {
  const st = STATUS[task.last_run_status ?? ""] ?? { label: "in progress", dot: "bg-sky-500" };
  const pct = typeof progress === "number" ? Math.min(Math.max(progress, 0), 100) : null;
  const moving = task.last_run_status === "running" || task.last_run_status === "queued";
  return (
    <Link
      href={taskResultHref(task.id, task.last_run_id)}
      className="block rounded-xl border border-[#e4e2dc] bg-white px-3 py-2.5 transition-colors hover:border-[#1f3550]/40 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring dark:border-border dark:bg-card"
    >
      <span className="flex items-center gap-2">
        <span aria-hidden className={cn("h-2 w-2 shrink-0 rounded-full", st.dot)} />
        <span className="min-w-0 flex-1 truncate text-sm font-medium text-[#1f2937] dark:text-foreground">
          {task.title}
        </span>
      </span>
      <span className={cn("mt-0.5 line-clamp-2 block pl-4 text-xs", secondary)}>
        {agent ?? "Unassigned"} · {st.label}
      </span>
      <span
        role="progressbar"
        aria-label={`${task.title} progress`}
        aria-valuemin={0}
        aria-valuemax={100}
        aria-valuenow={pct ?? undefined}
        aria-valuetext={pct == null ? st.label : `${pct}%`}
        className="mt-2 block h-1.5 overflow-hidden rounded-full bg-[#e4e2dc] dark:bg-muted"
      >
        <span
          className={cn(
            "block h-full rounded-full bg-[#1f3550] dark:bg-primary",
            pct == null && (moving ? "w-1/3 animate-chat-pulse" : "w-1/3 opacity-40")
          )}
          style={pct == null ? undefined : { width: `${pct}%` }}
        />
      </span>
    </Link>
  );
}

function RailHeading({ id, title, href, link }: { id: string; title: string; href?: string; link?: string }) {
  return (
    <div className="mb-2.5 flex items-baseline justify-between gap-2">
      <h2 id={id} className="text-xs font-semibold uppercase tracking-wide text-[#4b5563] dark:text-muted-foreground">
        {title}
      </h2>
      {href && link ? (
        <Link
          href={href}
          className="rounded text-xs font-medium text-[#1f3550] hover:underline focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring dark:text-primary"
        >
          {link}
        </Link>
      ) : null}
    </div>
  );
}

function Stat({ label, value }: { label: string; value: string }) {
  return (
    <div className="flex items-baseline justify-between gap-2">
      <dt className={cn("text-sm", secondary)}>{label}</dt>
      <dd className="truncate text-sm font-semibold tabular-nums text-[#1f2937] dark:text-foreground">{value}</dd>
    </div>
  );
}

function RailSkeleton({ rows }: { rows: number }) {
  return (
    <div className="space-y-2">
      {Array.from({ length: rows }).map((_, i) => (
        <div key={i} className="h-16 animate-chat-shimmer rounded-xl border border-[#e4e2dc] bg-white/60 dark:border-border dark:bg-muted/40" />
      ))}
    </div>
  );
}

function count(n: number | undefined): string {
  return typeof n === "number" ? String(n) : "—";
}

/** Usage summed from the response envelopes already in the transcript. */
function totals(messages: ChatMessage[]): {
  turns: number;
  tokens: number;
  cost: number;
  model: string | null;
} {
  let tokens = 0;
  let cost = 0;
  let model: string | null = null;
  let turns = 0;

  for (const m of messages) {
    if (m.role === "user" || m.role === "agent") turns += 1;
    const envelope = m.metadata?.response as ChatResponse | undefined;
    const usage = envelope?.usage;
    if (!usage) continue;
    tokens += (usage.input_tokens ?? 0) + (usage.output_tokens ?? 0);
    if (typeof usage.cost_usd === "number") cost += usage.cost_usd;
    if (usage.model) model = usage.model;
  }

  return { turns, tokens, cost, model };
}
