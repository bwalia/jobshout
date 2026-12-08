/**
 * What a scheduled task fires. "blog" runs the article pipeline, which can
 * either write supplied topics or discover a trending one each time it fires.
 */
export type ScheduledTaskType =
  | "agent"
  | "workflow"
  | "blog"
  | "multi_agent"
  // Career Agent schedules. career_apply prepares materials unattended —
  // scoring, tailoring the CV and drafting the cover letter — and submits
  // nothing; see Runner.dispatchCareerApply.
  | "career_scan"
  | "career_apply";

export interface ScheduledTask {
  id: string;
  org_id: string;
  name: string;
  description: string | null;
  task_type: ScheduledTaskType;
  agent_id: string | null;
  workflow_id: string | null;
  input_prompt: string;
  input_json: Record<string, unknown>;
  provider_config_id: string | null;
  model_override: string | null;
  schedule_type: "cron" | "interval" | "once";
  cron_expression: string | null;
  interval_seconds: number | null;
  run_at: string | null;
  status: "active" | "paused" | "completed" | "failed";
  last_run_at: string | null;
  next_run_at: string | null;
  run_count: number;
  max_runs: number | null;
  retry_on_failure: boolean;
  max_retries: number;
  priority: "low" | "medium" | "high" | "critical";
  tags: string[];
  created_by: string | null;
  created_at: string;
  updated_at: string;
}

export interface CreateScheduledTaskRequest {
  name: string;
  description?: string;
  task_type: ScheduledTaskType;
  agent_id?: string;
  workflow_id?: string;
  input_prompt: string;
  input_json?: Record<string, unknown>;
  provider_config_id?: string;
  model_override?: string;
  schedule_type: "cron" | "interval" | "once";
  cron_expression?: string;
  interval_seconds?: number;
  run_at?: string;
  max_runs?: number;
  retry_on_failure?: boolean;
  max_retries?: number;
  priority?: "low" | "medium" | "high" | "critical";
  tags?: string[];
}

export interface UpdateScheduledTaskRequest {
  name?: string;
  /** Which agent runs the task — for article schedules, the writer. "" clears. */
  agent_id?: string;
  /** Which workflow a workflow task runs. "" clears. */
  workflow_id?: string;
  description?: string;
  input_prompt?: string;
  /**
   * Replaced whole, not merged — send the complete object. Omit the field to
   * leave what is stored untouched.
   */
  input_json?: Record<string, unknown>;
  cron_expression?: string;
  interval_seconds?: number;
  /** RFC 3339. For a one-time task this also moves when it runs. */
  run_at?: string;
  status?: "active" | "paused" | "completed";
  max_runs?: number;
  retry_on_failure?: boolean;
  max_retries?: number;
  priority?: "low" | "medium" | "high" | "critical";
  /** Replaces the stored tags. Omit to leave them. */
  tags?: string[];
  model_override?: string;
}

export interface ScheduledTaskRun {
  id: string;
  scheduled_task_id: string;
  execution_id: string | null;
  workflow_run_id: string | null;
  status: "pending" | "running" | "completed" | "failed";
  output: string | null;
  error_message: string | null;
  started_at: string | null;
  completed_at: string | null;
  created_at: string;
  /** The Tasks-menu task following this run (a manual run still going). */
  job_id?: string;
}
