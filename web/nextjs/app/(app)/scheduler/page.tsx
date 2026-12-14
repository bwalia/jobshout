"use client";

import { useState } from "react";
import {
  useScheduledTasks,
  useCreateScheduledTask,
  useUpdateScheduledTask,
  useDeleteScheduledTask,
  useScheduledTaskRuns,
  useRunScheduledTaskOnce,
  resultHrefForRun,
} from "@/lib/hooks/useScheduler";
import { useAllAgents } from "@/lib/hooks/useAgents";
import { ModelPicker, type ModelSelection } from "@/components/agent/ModelPicker";
import { useWorkflows } from "@/lib/hooks/useWorkflows";
import { agentHref } from "@/lib/agents/links";
import { useAgentSchemas } from "@/lib/hooks/useAgentSchemas";
import { fieldDefault, fieldOptions } from "@/lib/agents/input-schemas";
import Link from "next/link";
import type {
  CreateScheduledTaskRequest,
  ScheduledTask,
  ScheduledTaskType,
} from "@/lib/types/scheduler";

const CRON_PRESETS = [
  { label: "Every 5 minutes", value: "*/5 * * * *" },
  { label: "Every 15 minutes", value: "*/15 * * * *" },
  { label: "Every hour", value: "0 * * * *" },
  { label: "Every 6 hours", value: "0 */6 * * *" },
  { label: "Daily at midnight", value: "0 0 * * *" },
  { label: "Daily at 9 AM", value: "0 9 * * *" },
  { label: "Weekly (Monday 9 AM)", value: "0 9 * * 1" },
  { label: "Custom", value: "" },
];

/**
 * How an article schedule decides what to write about.
 *
 * "focused" is the middle ground people actually want from a nightly job:
 * "trending" writes about whatever is popular and cannot be steered, while
 * "fixed" writes the same subject every single night.
 */
type BlogMode = "trending" | "focused" | "fixed";

const BLOG_MODES: { value: BlogMode; label: string; hint: string }[] = [
  {
    value: "trending",
    label: "Anything trending",
    hint: "Finds its own subjects from Hacker News, arXiv and blog feeds.",
  },
  {
    value: "focused",
    label: "Trending, in my areas",
    hint: "Searches your areas as well as the trending list, and writes what is current in them.",
  },
  {
    value: "fixed",
    label: "A fixed subject",
    hint: "Writes the same subject on every run — best for one-off or weekly schedules.",
  },
];

/**
 * The Article Writer's builtin marker, used to pull its audience choices out
 * of GET /agent-schemas.
 *
 * The readers themselves are NOT listed here. They live in one place — the Go
 * audience registry — and this screen reads them, so adding a reader does not
 * mean editing TypeScript. See .claude/rules/agent-modules.md.
 */
const ARTICLE_WRITER = "article_writer";

/** Splits the focus-areas box on commas and newlines. */
function parseFocusAreas(raw: string): string[] {
  return raw
    .split(/[\n,]/)
    .map((s) => s.trim())
    .filter(Boolean);
}

/** A stored time as the value of a datetime-local input, in local time. */
function toLocalInput(iso: string): string {
  const d = new Date(iso);
  return new Date(d.getTime() - d.getTimezoneOffset() * 60_000).toISOString().slice(0, 16);
}

const PRIORITY_COLORS: Record<string, string> = {
  low: "bg-gray-100 text-gray-700 dark:bg-gray-800 dark:text-gray-300",
  medium: "bg-blue-100 text-blue-700 dark:bg-blue-900/30 dark:text-blue-400",
  high: "bg-orange-100 text-orange-700 dark:bg-orange-900/30 dark:text-orange-400",
  critical: "bg-red-100 text-red-700 dark:bg-red-900/30 dark:text-red-400",
};

// Readable names for the chips on a schedule card; the raw enum values
// ("agent", "active") read as debug output.
const TYPE_LABELS: Record<string, string> = {
  agent: "Agent run",
  workflow: "Workflow run",
  blog: "Articles",
  multi_agent: "Multi-agent job",
  career_scan: "Job scan",
  career_apply: "Job applications",
};

const STATUS_LABELS: Record<string, string> = {
  active: "Active",
  paused: "Paused",
  completed: "Finished",
  failed: "Failed",
};

const STATUS_COLORS: Record<string, string> = {
  active: "bg-green-100 text-green-700 dark:bg-green-900/30 dark:text-green-400",
  paused: "bg-orange-100 text-orange-700 dark:bg-orange-900/30 dark:text-orange-400",
  completed: "bg-blue-100 text-blue-700 dark:bg-blue-900/30 dark:text-blue-400",
  failed: "bg-red-100 text-red-700 dark:bg-red-900/30 dark:text-red-400",
};

export default function SchedulerPage() {
  const { data: tasksResponse, isLoading } = useScheduledTasks();
  const { data: agentsResponse } = useAllAgents();
  const { data: workflowsResponse } = useWorkflows({ per_page: 100 });
  const { data: agentCatalog } = useAgentSchemas();
  const createMutation = useCreateScheduledTask();
  const updateMutation = useUpdateScheduledTask();
  const deleteMutation = useDeleteScheduledTask();
  const runOnceMutation = useRunScheduledTaskOnce();

  const [showForm, setShowForm] = useState(false);
  // Article-schedule state. Kept out of `form` because it does not map onto
  // CreateScheduledTaskRequest directly — it is assembled into input_json on
  // submit, which is the shape the dispatcher reads back on every fire.
  const [blogMode, setBlogMode] = useState<BlogMode>("trending");
  const [trendingCount, setTrendingCount] = useState(1);
  const [blogTopic, setBlogTopic] = useState("");
  const [blogContext, setBlogContext] = useState("");
  const [focusAreas, setFocusAreas] = useState("");
  // Who the schedule writes for, and the sector it frames everything in. These
  // are what make two article schedules different things rather than two copies
  // of the same one.
  const [blogAudience, setBlogAudience] = useState("");
  const [blogIndustry, setBlogIndustry] = useState("");
  const [autoPublish, setAutoPublish] = useState(false);
  // The schedule's own model; empty is the writer agent's. Lets the nightly
  // run stay on Ollama while hand-started runs use the agent's Claude.
  const [blogModel, setBlogModel] = useState<ModelSelection>({ provider: "", model: "" });
  // Set while editing an existing schedule; null means the form creates one.
  const [editingId, setEditingId] = useState<string | null>(null);
  const [cronPreset, setCronPreset] = useState("0 * * * *");
  const [form, setForm] = useState<CreateScheduledTaskRequest>({
    name: "",
    task_type: "agent",
    input_prompt: "",
    schedule_type: "cron",
    cron_expression: "0 * * * *",
    priority: "medium",
    retry_on_failure: false,
    max_retries: 3,
    tags: [],
  });

  const agents = agentsResponse?.data ?? [];
  const workflows = workflowsResponse?.data ?? [];
  // The Article Writer and its clones — one per website or project, each with
  // its own model, style, keywords and destination.
  const writers = agents.filter((a) => a.metadata?.builtin === "article_writer");
  const tasks = tasksResponse?.data ?? [];
  const catalog = agentCatalog ?? [];
  const audiences = fieldOptions(catalog, ARTICLE_WRITER, "audience");
  // "" is the server's default reader. Showing the catalog's default keeps the
  // picker honest while the form's own value stays empty, which is how the
  // default is stored.
  const defaultAudience = fieldDefault(catalog, ARTICLE_WRITER, "audience");

  // Each article mode needs its own thing filled in; without it every fire
  // would fail, so it is refused here rather than at dispatch time.
  const canSubmit =
    form.task_type !== "blog" ||
    (blogMode === "trending" && true) ||
    (blogMode === "focused" && parseFocusAreas(focusAreas).length > 0) ||
    (blogMode === "fixed" && blogTopic.trim() !== "");

  /** The generate request a fire will decode. */
  function buildBlogInput(): Record<string, unknown> {
    // The reader and the sector are run-level: every brief a fire produces
    // inherits them, including the ones a trending run discovers for itself.
    const base = {
      auto_publish: autoPublish,
      ...(blogAudience ? { audience: blogAudience } : {}),
      ...(blogIndustry.trim() ? { industry: blogIndustry.trim() } : {}),
      ...(blogModel.provider ? { provider: blogModel.provider } : {}),
      ...(blogModel.model ? { model: blogModel.model } : {}),
    };
    if (blogMode === "fixed") {
      return {
        ...base,
        briefs: [
          {
            topic: blogTopic.trim(),
            ...(blogContext.trim() ? { context: blogContext.trim() } : {}),
          },
        ],
      };
    }
    // Trending carries no topics on purpose — each run discovers its own.
    return {
      ...base,
      trending: true,
      trending_count: trendingCount,
      ...(blogMode === "focused" ? { focus: parseFocusAreas(focusAreas) } : {}),
    };
  }

  function resetForm() {
    setShowForm(false);
    setEditingId(null);
    setBlogMode("trending");
    setTrendingCount(1);
    setBlogTopic("");
    setBlogContext("");
    setFocusAreas("");
    setBlogAudience("");
    setBlogIndustry("");
    setAutoPublish(false);
    setBlogModel({ provider: "", model: "" });
    setCronPreset("0 * * * *");
    setForm({
      name: "",
      task_type: "agent",
      input_prompt: "",
      schedule_type: "cron",
      cron_expression: "0 * * * *",
      priority: "medium",
      retry_on_failure: false,
      max_retries: 3,
      tags: [],
    });
  }

  /** Loads an existing schedule into the form so it can be changed. */
  function startEditing(task: ScheduledTask) {
    const input = task.input_json ?? {};
    const focus = Array.isArray(input.focus) ? (input.focus as string[]) : [];
    const briefs = Array.isArray(input.briefs)
      ? (input.briefs as { topic?: string; context?: string }[])
      : [];

    setEditingId(task.id);
    setForm({
      name: task.name,
      description: task.description ?? undefined,
      task_type: task.task_type,
      agent_id: task.agent_id ?? undefined,
      workflow_id: task.workflow_id ?? undefined,
      input_prompt: task.input_prompt,
      schedule_type: task.schedule_type,
      cron_expression: task.cron_expression ?? undefined,
      interval_seconds: task.interval_seconds ?? undefined,
      run_at: task.run_at ? toLocalInput(task.run_at) : undefined,
      priority: task.priority,
      retry_on_failure: task.retry_on_failure,
      max_retries: task.max_retries,
      tags: task.tags ?? [],
    });

    // Show the cron in the dropdown when it matches a preset, and as custom
    // text when it does not, rather than silently rewriting the user's spec.
    const preset = CRON_PRESETS.find((p) => p.value === task.cron_expression);
    setCronPreset(preset ? preset.value : "");

    setAutoPublish(input.auto_publish === true);
    setBlogAudience(typeof input.audience === "string" ? input.audience : "");
    setBlogIndustry(typeof input.industry === "string" ? input.industry : "");
    setBlogModel({
      provider: typeof input.provider === "string" ? input.provider : "",
      model: typeof input.model === "string" ? input.model : "",
    });
    if (input.trending === true) {
      setBlogMode(focus.length > 0 ? "focused" : "trending");
      setTrendingCount(
        typeof input.trending_count === "number" ? input.trending_count : 1
      );
      setFocusAreas(focus.join(", "));
      setBlogTopic("");
      setBlogContext("");
    } else if (briefs.length > 0) {
      setBlogMode("fixed");
      setBlogTopic(briefs[0].topic ?? "");
      setBlogContext(briefs[0].context ?? "");
      setFocusAreas("");
    }
    setShowForm(true);
  }

  async function handleSubmit(e: React.FormEvent) {
    e.preventDefault();

    const inputJSON =
      form.task_type === "blog" ? buildBlogInput() : form.input_json;
    // datetime-local has no zone; the server takes RFC 3339 so the time the
    // user picked is the time it runs, wherever the server is.
    const runAt =
      form.schedule_type === "once" && form.run_at
        ? new Date(form.run_at).toISOString()
        : undefined;

    if (editingId) {
      // Every field the form shows except task_type and schedule_type, which
      // are locked while editing: changing what a task is would leave its
      // stored input meaningless, and deleting it is the honest way to do that.
      await updateMutation.mutateAsync({
        id: editingId,
        payload: {
          name: form.name,
          description: form.description,
          input_prompt: form.input_prompt,
          ...(inputJSON ? { input_json: inputJSON } : {}),
          ...(form.cron_expression
            ? { cron_expression: form.cron_expression }
            : {}),
          ...(form.interval_seconds
            ? { interval_seconds: form.interval_seconds }
            : {}),
          ...(runAt ? { run_at: runAt } : {}),
          priority: form.priority,
          retry_on_failure: form.retry_on_failure,
          ...(form.max_retries !== undefined ? { max_retries: form.max_retries } : {}),
          ...(form.task_type === "workflow"
            ? { workflow_id: form.workflow_id ?? "" }
            : form.task_type === "agent" || form.task_type === "blog"
              ? { agent_id: form.agent_id ?? "" }
              : {}),
        },
      });
    } else {
      const payload: CreateScheduledTaskRequest = { ...form, run_at: runAt };
      if (inputJSON) payload.input_json = inputJSON;
      await createMutation.mutateAsync(payload);
    }

    resetForm();
  }

  function formatSchedule(task: (typeof tasks)[0]): string {
    if (task.schedule_type === "cron" && task.cron_expression) {
      const preset = CRON_PRESETS.find((p) => p.value === task.cron_expression);
      return preset ? preset.label : `Cron: ${task.cron_expression}`;
    }
    if (task.schedule_type === "interval" && task.interval_seconds) {
      const h = Math.floor(task.interval_seconds / 3600);
      const m = Math.floor((task.interval_seconds % 3600) / 60);
      return h > 0 ? `Every ${h}h ${m}m` : `Every ${m}m`;
    }
    if (task.schedule_type === "once" && task.run_at) {
      return `Once: ${new Date(task.run_at).toLocaleString()}`;
    }
    return task.schedule_type;
  }

  return (
    <div className="mx-auto max-w-5xl space-y-8">
      <div className="flex items-center justify-between">
        <div>
          <h1 className="text-2xl font-bold tracking-tight">Schedules</h1>
          <p className="mt-1 text-sm text-muted-foreground">
            Schedule agent and workflow executions with cron, interval, or one-time triggers.
          </p>
        </div>
        <button
          onClick={() => (showForm ? resetForm() : setShowForm(true))}
          className="inline-flex h-9 items-center rounded-md bg-primary px-4 text-sm font-medium text-primary-foreground hover:bg-primary/90"
        >
          {showForm ? "Cancel" : "Schedule Task"}
        </button>
      </div>

      {/* Create form */}
      {showForm && (
        <section className="rounded-xl border border-border bg-card p-6">
          <h2 className="text-base font-semibold">
            {editingId ? "Edit schedule" : "New Scheduled Task"}
          </h2>
          <form onSubmit={handleSubmit} className="mt-4 space-y-4">
            <div className="grid grid-cols-1 gap-4 sm:grid-cols-2">
              <div className="space-y-2">
                <label className="text-sm font-medium">Name</label>
                <input
                  type="text"
                  value={form.name}
                  onChange={(e) => setForm({ ...form, name: e.target.value })}
                  placeholder="Daily report generation"
                  required
                  className="flex h-10 w-full rounded-md border border-input bg-background px-3 py-2 text-sm focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring"
                />
              </div>

              <div className="space-y-2">
                <label htmlFor="task-type" className="text-sm font-medium">Task Type</label>
                {/* The target belongs to the type: an agent picked for an agent
                    run must not ride along into a workflow or article schedule. */}
                <select
                  id="task-type"
                  disabled={Boolean(editingId)}
                  value={form.task_type}
                  onChange={(e) =>
                    setForm({
                      ...form,
                      task_type: e.target.value as ScheduledTaskType,
                      agent_id: undefined,
                      workflow_id: undefined,
                    })
                  }
                  className="flex h-10 w-full rounded-md border border-input bg-background px-3 py-2 text-sm focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring disabled:opacity-60"
                >
                  <option value="agent">Agent Execution</option>
                  <option value="workflow">Workflow Execution</option>
                  <option value="blog">Write articles</option>
                </select>
                {editingId && (
                  <p className="text-xs text-muted-foreground">
                    Can&apos;t be changed on an existing schedule. Create a new one instead.
                  </p>
                )}
              </div>

              {form.task_type === "agent" && (
                <div className="space-y-2">
                  <label htmlFor="task-agent" className="text-sm font-medium">Agent</label>
                  {/* Required: an agent schedule without one fires nothing. */}
                  <select
                    id="task-agent"
                    value={form.agent_id ?? ""}
                    onChange={(e) => setForm({ ...form, agent_id: e.target.value || undefined })}
                    required
                    className="flex h-10 w-full rounded-md border border-input bg-background px-3 py-2 text-sm focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring"
                  >
                    <option value="">Select an agent...</option>
                    {agents.map((a) => (
                      <option key={a.id} value={a.id}>
                        {a.name} ({a.role})
                      </option>
                    ))}
                  </select>
                </div>
              )}

              {form.task_type === "workflow" && (
                <div className="space-y-2">
                  <label htmlFor="task-workflow" className="text-sm font-medium">Workflow</label>
                  {/* Required: a workflow schedule without one fires nothing. */}
                  <select
                    id="task-workflow"
                    value={form.workflow_id ?? ""}
                    onChange={(e) => setForm({ ...form, workflow_id: e.target.value || undefined })}
                    required
                    className="flex h-10 w-full rounded-md border border-input bg-background px-3 py-2 text-sm focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring"
                  >
                    <option value="">Select a workflow...</option>
                    {workflows.map((w) => (
                      <option key={w.id} value={w.id}>
                        {w.name}
                      </option>
                    ))}
                  </select>
                  {workflows.length === 0 && (
                    <p className="text-xs text-muted-foreground">
                      No workflows yet.{" "}
                      <Link href="/workflows/new" className="text-primary hover:underline">
                        Create one
                      </Link>{" "}
                      first.
                    </p>
                  )}
                </div>
              )}

              {form.task_type === "blog" && writers.length > 1 && (
                <div className="space-y-2 sm:col-span-2">
                  <label className="text-sm font-medium">Writer</label>
                  <select
                    value={form.agent_id ?? ""}
                    onChange={(e) => setForm({ ...form, agent_id: e.target.value || undefined })}
                    className="flex h-10 w-full rounded-md border border-input bg-background px-3 py-2 text-sm focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring"
                  >
                    <option value="">Article Writer (default)</option>
                    {writers.map((a) => (
                      <option key={a.id} value={a.id}>
                        {a.name}
                      </option>
                    ))}
                  </select>
                  <p className="text-xs text-muted-foreground">
                    The writer&apos;s own style, keywords and website apply unless this schedule sets them.
                  </p>
                </div>
              )}

              {form.task_type === "blog" && (
                <div className="space-y-2 sm:col-span-2">
                  <label className="text-sm font-medium">Written for</label>
                  <select
                    value={blogAudience || defaultAudience}
                    onChange={(e) =>
                      setBlogAudience(
                        e.target.value === defaultAudience ? "" : e.target.value
                      )
                    }
                    disabled={audiences.length === 0}
                    className="flex h-10 w-full rounded-md border border-input bg-background px-3 py-2 text-sm focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring disabled:opacity-60"
                  >
                    {audiences.length === 0 ? (
                      <option value="">Loading audiences…</option>
                    ) : (
                      audiences.map((a) => (
                        <option key={a.value} value={a.value}>
                          {a.label}
                        </option>
                      ))
                    )}
                  </select>
                  <p className="text-xs text-muted-foreground">
                    Changes how each article is researched, planned, written and
                    reviewed — not just its wording. Run one schedule for
                    developers and another for the business side, and each
                    picks its own subjects without blocking the other.
                  </p>

                  <label className="text-sm font-medium">
                    Industry{" "}
                    <span className="font-normal text-muted-foreground">
                      (optional)
                    </span>
                  </label>
                  <input
                    type="text"
                    value={blogIndustry}
                    onChange={(e) => setBlogIndustry(e.target.value)}
                    placeholder="NHS trusts, 3PL logistics, commercial property"
                    className="flex h-10 w-full rounded-md border border-input bg-background px-3 py-2 text-sm focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring"
                  />
                  <p className="text-xs text-muted-foreground">
                    Frames the examples and consequences for one sector, and
                    steers what the researcher goes looking for.
                  </p>

                  <label htmlFor="schedule-model" className="text-sm font-medium">
                    Model
                  </label>
                  <ModelPicker
                    id="schedule-model"
                    value={blogModel}
                    onChange={setBlogModel}
                    includeAuto={false}
                    defaultLabel="The writer's model"
                  />
                  <p className="text-xs text-muted-foreground">
                    What this schedule writes with. Runs you start by hand keep
                    the writer&apos;s own model.
                  </p>

                  <label className="pt-2 text-sm font-medium">What to write about</label>
                  <select
                    value={blogMode}
                    onChange={(e) => setBlogMode(e.target.value as BlogMode)}
                    className="flex h-10 w-full rounded-md border border-input bg-background px-3 py-2 text-sm focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring"
                  >
                    {BLOG_MODES.map((m) => (
                      <option key={m.value} value={m.value}>
                        {m.label}
                      </option>
                    ))}
                  </select>
                  <p className="text-xs text-muted-foreground">
                    {BLOG_MODES.find((m) => m.value === blogMode)?.hint}
                  </p>

                  {blogMode !== "fixed" ? (
                    <>
                      {blogMode === "focused" && (
                        <>
                          <label className="text-sm font-medium">
                            My areas
                          </label>
                          <textarea
                            rows={2}
                            value={focusAreas}
                            onChange={(e) => setFocusAreas(e.target.value)}
                            placeholder="Postgres, Kubernetes networking, AI infrastructure"
                            className="flex w-full rounded-md border border-input bg-background px-3 py-2 text-sm focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring"
                          />
                          <p className="text-xs text-muted-foreground">
                            One per line, or separated by commas. If nothing in
                            your areas is current on a given night, it writes
                            about the closest thing it found and says so on the
                            run.
                          </p>
                        </>
                      )}
                      <p className="text-xs text-muted-foreground">
                        Each run picks a subject it has not covered in the last
                        two weeks, researches it and writes it up.
                      </p>
                      <label className="text-sm font-medium">
                        Articles per run
                      </label>
                      <input
                        type="number"
                        min={1}
                        max={5}
                        value={trendingCount}
                        onChange={(e) =>
                          setTrendingCount(Math.max(1, Number(e.target.value) || 1))
                        }
                        className="flex h-10 w-full rounded-md border border-input bg-background px-3 py-2 text-sm focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring"
                      />
                      <p className="text-xs text-muted-foreground">
                        Each article takes a few minutes to research and write.
                      </p>
                    </>
                  ) : (
                    <>
                      <label className="text-sm font-medium">Topic</label>
                      <input
                        type="text"
                        value={blogTopic}
                        onChange={(e) => setBlogTopic(e.target.value)}
                        placeholder="Kubernetes Gateway API replacing Ingress"
                        className="flex h-10 w-full rounded-md border border-input bg-background px-3 py-2 text-sm focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring"
                      />
                      <label className="text-sm font-medium">
                        Context{" "}
                        <span className="font-normal text-muted-foreground">
                          (optional)
                        </span>
                      </label>
                      <textarea
                        rows={2}
                        value={blogContext}
                        onChange={(e) => setBlogContext(e.target.value)}
                        placeholder="Angle, points to cover, things to avoid"
                        className="flex w-full rounded-md border border-input bg-background px-3 py-2 text-sm focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring"
                      />
                      <p className="text-xs text-muted-foreground">
                        The same topic every run — useful for a subject that
                        keeps moving, less so otherwise.
                      </p>
                    </>
                  )}

                  <label className="flex items-start gap-2 pt-2">
                    <input
                      type="checkbox"
                      checked={autoPublish}
                      onChange={(e) => setAutoPublish(e.target.checked)}
                      className="mt-0.5 h-4 w-4 rounded border-input"
                    />
                    <span className="text-sm">
                      Publish for review automatically
                      <span className="mt-0.5 block text-xs font-normal text-muted-foreground">
                        Files each finished article in every destination this
                        server has — the CMS as a draft, JobShout.com Insights
                        for editor review — so it is waiting for you in the
                        morning. Nothing goes live until someone approves it.
                      </span>
                    </span>
                  </label>
                </div>
              )}

              <div className="space-y-2">
                <label htmlFor="schedule-type" className="text-sm font-medium">Schedule Type</label>
                <select
                  id="schedule-type"
                  disabled={Boolean(editingId)}
                  value={form.schedule_type}
                  onChange={(e) =>
                    setForm({
                      ...form,
                      schedule_type: e.target.value as "cron" | "interval" | "once",
                    })
                  }
                  className="flex h-10 w-full rounded-md border border-input bg-background px-3 py-2 text-sm focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring disabled:opacity-60"
                >
                  <option value="cron">Cron Expression</option>
                  <option value="interval">Fixed Interval</option>
                  <option value="once">One-Time</option>
                </select>
                {editingId && (
                  <p className="text-xs text-muted-foreground">
                    Can&apos;t be changed on an existing schedule; its timing below can.
                  </p>
                )}
              </div>

              {form.schedule_type === "cron" && (
                <>
                  <div className="space-y-2">
                    <label className="text-sm font-medium">Cron Preset</label>
                    <select
                      value={cronPreset}
                      onChange={(e) => {
                        setCronPreset(e.target.value);
                        if (e.target.value) {
                          setForm({ ...form, cron_expression: e.target.value });
                        }
                      }}
                      className="flex h-10 w-full rounded-md border border-input bg-background px-3 py-2 text-sm focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring"
                    >
                      {CRON_PRESETS.map((p) => (
                        <option key={p.label} value={p.value}>
                          {p.label}
                        </option>
                      ))}
                    </select>
                  </div>
                  <div className="space-y-2">
                    <label className="text-sm font-medium">Cron Expression</label>
                    <input
                      type="text"
                      value={form.cron_expression ?? ""}
                      onChange={(e) => setForm({ ...form, cron_expression: e.target.value })}
                      placeholder="*/5 * * * *"
                      className="flex h-10 w-full rounded-md border border-input bg-background px-3 py-2 text-sm font-mono focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring"
                    />
                  </div>
                </>
              )}

              {form.schedule_type === "interval" && (
                <div className="space-y-2">
                  <label className="text-sm font-medium">Interval (seconds)</label>
                  <input
                    type="number"
                    value={form.interval_seconds ?? 3600}
                    onChange={(e) => {
                      const n = parseInt(e.target.value, 10);
                      setForm({
                        ...form,
                        interval_seconds: Number.isFinite(n) ? n : undefined,
                      });
                    }}
                    min={60}
                    className="flex h-10 w-full rounded-md border border-input bg-background px-3 py-2 text-sm focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring"
                  />
                </div>
              )}

              {form.schedule_type === "once" && (
                <div className="space-y-2">
                  <label className="text-sm font-medium">Run At</label>
                  <input
                    type="datetime-local"
                    value={form.run_at ?? ""}
                    onChange={(e) => setForm({ ...form, run_at: e.target.value })}
                    className="flex h-10 w-full rounded-md border border-input bg-background px-3 py-2 text-sm focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring"
                  />
                </div>
              )}

              <div className="space-y-2">
                <label className="text-sm font-medium">Priority</label>
                <select
                  value={form.priority}
                  onChange={(e) =>
                    setForm({
                      ...form,
                      priority: e.target.value as "low" | "medium" | "high" | "critical",
                    })
                  }
                  className="flex h-10 w-full rounded-md border border-input bg-background px-3 py-2 text-sm focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring"
                >
                  <option value="low">Low</option>
                  <option value="medium">Medium</option>
                  <option value="high">High</option>
                  <option value="critical">Critical</option>
                </select>
              </div>
            </div>

            {/* An article schedule carries its instruction in the topic and
                context fields above, so the generic prompt would be a second
                place to say the same thing — and a confusing one. */}
            {form.task_type !== "blog" && (
              <div className="space-y-2">
                <label className="text-sm font-medium">Prompt / Input</label>
                <textarea
                  value={form.input_prompt}
                  onChange={(e) => setForm({ ...form, input_prompt: e.target.value })}
                  placeholder="Describe the task for the agent..."
                  rows={3}
                  className="flex w-full rounded-md border border-input bg-background px-3 py-2 text-sm focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring"
                />
              </div>
            )}

            <div className="flex items-center gap-4">
              <div className="flex items-center gap-2">
                <input
                  type="checkbox"
                  id="retry"
                  checked={form.retry_on_failure}
                  onChange={(e) => setForm({ ...form, retry_on_failure: e.target.checked })}
                  className="h-4 w-4 rounded border-input"
                />
                <label htmlFor="retry" className="text-sm">
                  Retry on failure
                </label>
              </div>
              {form.retry_on_failure && (
                <div className="flex items-center gap-2">
                  <label className="text-sm">Max retries:</label>
                  <input
                    type="number"
                    value={form.max_retries ?? ""}
                    onChange={(e) => {
                      const n = parseInt(e.target.value, 10);
                      setForm({
                        ...form,
                        max_retries: Number.isFinite(n) ? n : undefined,
                      });
                    }}
                    min={1}
                    max={10}
                    className="flex h-8 w-16 rounded-md border border-input bg-background px-2 text-sm"
                  />
                </div>
              )}
            </div>

            <button
              type="submit"
              disabled={
                createMutation.isPending || updateMutation.isPending || !canSubmit
              }
              className="inline-flex h-9 items-center rounded-md bg-primary px-4 text-sm font-medium text-primary-foreground hover:bg-primary/90 disabled:opacity-50"
            >
              {editingId
                ? updateMutation.isPending
                  ? "Saving..."
                  : "Save changes"
                : createMutation.isPending
                  ? "Creating..."
                  : "Create Scheduled Task"}
            </button>
          </form>
        </section>
      )}

      {/* Task list */}
      {isLoading ? (
        <div className="flex items-center justify-center py-12">
          <div className="h-6 w-6 animate-spin rounded-full border-2 border-primary border-t-transparent" />
        </div>
      ) : tasks.length === 0 ? (
        <div className="rounded-xl border border-dashed border-border p-12 text-center">
          <p className="text-sm text-muted-foreground">No scheduled tasks yet.</p>
          <button type="button" onClick={() => setShowForm(true)} className="mt-4 inline-flex items-center gap-1.5 rounded-md bg-primary px-4 py-2 text-sm font-medium text-primary-foreground hover:opacity-90">
            Schedule a task
          </button>
        </div>
      ) : (
        <div className="space-y-3">
          {tasks.map((task) => (
            <div
              key={task.id}
              className="rounded-xl border border-border bg-card p-5"
            >
              <div className="flex items-start justify-between">
                <div className="space-y-1">
                  <div className="flex items-center gap-2">
                    <h3 className="text-sm font-semibold">{task.name}</h3>
                    <span
                      className={`rounded-full px-2 py-0.5 text-xs font-medium ${
                        STATUS_COLORS[task.status] ?? ""
                      }`}
                    >
                      {STATUS_LABELS[task.status] ?? task.status}
                    </span>
                    <span
                      className={`rounded-full px-2 py-0.5 text-xs font-medium ${
                        PRIORITY_COLORS[task.priority] ?? ""
                      }`}
                    >
                      {task.priority} priority
                    </span>
                    <span className="rounded-full bg-accent px-2 py-0.5 text-xs">
                      {TYPE_LABELS[task.task_type] ?? task.task_type}
                    </span>
                    {/* What the schedule actually runs, one click away. */}
                    {task.workflow_id ? (
                      <Link
                        href={`/workflows/${task.workflow_id}`}
                        className="text-xs text-primary hover:underline"
                      >
                        {workflows.find((w) => w.id === task.workflow_id)?.name ?? "Open workflow"}
                      </Link>
                    ) : task.agent_id ? (
                      <Link
                        href={agentHref(task.agent_id)}
                        className="text-xs text-primary hover:underline"
                      >
                        {agents.find((a) => a.id === task.agent_id)?.name ?? "Open agent"}
                      </Link>
                    ) : null}
                  </div>
                  {task.description && (
                    <p className="text-xs text-muted-foreground">{task.description}</p>
                  )}
                  <div className="flex items-center gap-4 text-xs text-muted-foreground">
                    <span>Schedule: {formatSchedule(task)}</span>
                    <span>Runs: {task.run_count}{task.max_runs ? ` / ${task.max_runs}` : ""}</span>
                    {task.last_run_at && (
                      <span>Last: {new Date(task.last_run_at).toLocaleString()}</span>
                    )}
                    {task.next_run_at && (
                      <span>Next: {new Date(task.next_run_at).toLocaleString()}</span>
                    )}
                  </div>
                  {task.task_type === "blog" ? (
                    <p className="mt-1 max-w-xl truncate text-xs text-muted-foreground">
                      {describeBlogTask(task)}
                    </p>
                  ) : (
                    task.input_prompt && (
                      <p className="mt-1 max-w-xl truncate text-xs text-muted-foreground">
                        Prompt: {task.input_prompt}
                      </p>
                    )
                  )}
                  {/* A schedule is only trustworthy if you can see it fired and
                      what it produced, so history is shown inline rather than
                      behind another page. */}
                  <TaskRunHistory
                    taskId={task.id}
                    runCount={task.run_count}
                    workflowId={task.workflow_id}
                  />
                </div>

                <div className="flex items-center gap-2">
                  <button
                    type="button"
                    title="Run this schedule once now, without changing its next fire time"
                    disabled={
                      runOnceMutation.isPending &&
                      runOnceMutation.variables?.id === task.id
                    }
                    onClick={() =>
                      runOnceMutation.mutate({
                        id: task.id,
                        workflow_id: task.workflow_id,
                      })
                    }
                    className="inline-flex h-8 items-center rounded-md bg-primary px-3 text-xs font-medium text-primary-foreground hover:bg-primary/90 disabled:opacity-50"
                  >
                    {runOnceMutation.isPending &&
                    runOnceMutation.variables?.id === task.id
                      ? "Running…"
                      : "Run once"}
                  </button>
                  {task.status === "active" ? (
                    <button
                      onClick={() =>
                        updateMutation.mutate({
                          id: task.id,
                          payload: { status: "paused" },
                        })
                      }
                      className="inline-flex h-8 items-center rounded-md border border-input bg-background px-3 text-xs font-medium hover:bg-accent"
                    >
                      Pause
                    </button>
                  ) : task.status === "paused" ? (
                    <button
                      onClick={() =>
                        updateMutation.mutate({
                          id: task.id,
                          payload: { status: "active" },
                        })
                      }
                      className="inline-flex h-8 items-center rounded-md bg-green-600 px-3 text-xs font-medium text-white hover:bg-green-700"
                    >
                      Resume
                    </button>
                  ) : null}
                  <button
                    onClick={() => {
                      startEditing(task);
                      window.scrollTo({ top: 0, behavior: "smooth" });
                    }}
                    className="inline-flex h-8 items-center rounded-md border border-input bg-background px-3 text-xs font-medium hover:bg-accent"
                  >
                    Edit
                  </button>
                  <button
                    onClick={() => {
                      if (confirm("Delete this scheduled task?")) {
                        deleteMutation.mutate(task.id);
                      }
                    }}
                    className="inline-flex h-8 items-center rounded-md border border-red-200 bg-background px-3 text-xs font-medium text-red-600 hover:bg-red-50 dark:border-red-800 dark:hover:bg-red-900/20"
                  >
                    Delete
                  </button>
                </div>
              </div>
            </div>
          ))}
        </div>
      )}
    </div>
  );
}

/** One-line summary of what an article schedule writes each time it fires. */
function describeBlogTask(task: ScheduledTask): string {
  const input = task.input_json ?? {};
  const filed = input.auto_publish === true ? ", filed for review" : "";

  if (input.trending) {
    const n = Number(input.trending_count) || 1;
    const articles = `Writes ${n} article${n === 1 ? "" : "s"}`;
    const focus = Array.isArray(input.focus) ? (input.focus as string[]) : [];
    // Naming the areas matters more than the generic sentence: two nightly
    // schedules differing only by subject are otherwise indistinguishable here.
    const subject =
      focus.length > 0
        ? ` on what is current in ${focus.join(", ")}`
        : " on whatever is trending";
    return `${articles}${subject}, skipping subjects covered in the last two weeks${filed}`;
  }

  const briefs = Array.isArray(input.briefs) ? input.briefs : [];
  const topic = briefs[0]?.topic;
  return topic ? `Writes about: ${topic}${filed}` : "No topic configured";
}

/**
 * Recent runs of one scheduled task, with a link through to what a blog run
 * produced. The dispatcher stashes the blog run id in the run's output, which
 * is the only thread connecting a schedule to its articles.
 */
function TaskRunHistory({
  taskId,
  runCount,
  workflowId,
}: {
  taskId: string;
  runCount: number;
  workflowId?: string | null;
}) {
  const [open, setOpen] = useState(false);
  // Only fetched once opened — a page of twenty tasks should not fire twenty
  // history requests nobody asked for.
  const { data, isLoading } = useScheduledTaskRuns(open ? taskId : "");

  if (runCount === 0) {
    return (
      <p className="mt-1 text-xs text-muted-foreground">Has not run yet.</p>
    );
  }

  const runs = data?.data ?? [];

  return (
    <div className="mt-1">
      <button
        type="button"
        onClick={() => setOpen((v) => !v)}
        className="text-xs text-primary hover:underline"
      >
        {open ? "Hide history" : "Show history"}
      </button>

      {open && (
        <div className="mt-2 space-y-1">
          {isLoading && (
            <p className="text-xs text-muted-foreground">Loading...</p>
          )}
          {!isLoading && runs.length === 0 && (
            <p className="text-xs text-muted-foreground">No runs recorded.</p>
          )}
          {runs.map((run) => {
            const resultHref = resultHrefForRun(run, workflowId);
            return (
              <div
                key={run.id}
                className="flex flex-wrap items-center gap-2 text-xs text-muted-foreground"
              >
                <span
                  className={
                    run.status === "failed" ? "text-destructive" : "text-foreground"
                  }
                >
                  {run.status}
                </span>
                <span>
                  {run.started_at
                    ? new Date(run.started_at).toLocaleString()
                    : "—"}
                </span>
                {resultHref && (
                  <Link href={resultHref} className="text-primary hover:underline">
                    Open result
                  </Link>
                )}
                {run.error_message && (
                  <span className="text-destructive">{run.error_message}</span>
                )}
              </div>
            );
          })}
        </div>
      )}
    </div>
  );
}
