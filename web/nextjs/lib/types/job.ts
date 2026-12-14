/** A piece of work a user started anywhere in JobShout (the Tasks menu). */
export type JobStatus = "pending" | "running" | "paused" | "stopped" | "completed" | "failed";

export type JobAction = "pause" | "resume" | "stop" | "retry" | "delete";

export interface JobResult {
  url?: string;
  label?: string;
  [key: string]: unknown;
}

export interface Job {
  id: string;
  org_id: string;
  user_id?: string;
  user_name?: string;
  title: string;
  /** The feature it came from, in plain English ("Video Producer"). */
  source: string;
  /** agent_run, video_generation, workflow, import... */
  type: string;
  status: JobStatus;
  progress?: number;
  progress_message?: string;
  can_pause: boolean;
  can_stop: boolean;
  /** A pause or stop the work has not acted on yet. */
  control_requested?: "pause" | "stop" | null;
  has_checkpoint: boolean;
  input?: Record<string, unknown> | null;
  result?: JobResult | null;
  error_message?: string;
  usage_event_id?: string;
  run_kind?: string;
  run_id?: string;
  /** The Kanban card an agent launch made. */
  board_task_id?: string;
  agent_id?: string;
  retry_of?: string;
  started_at?: string;
  paused_at?: string;
  stopped_at?: string;
  stopped_by?: string;
  completed_at?: string;
  created_at: string;
  updated_at: string;
  /** What the signed-in user may do now. */
  actions: JobAction[];
}

export interface JobEvent {
  id: number;
  kind: "status" | "progress" | "control";
  status?: JobStatus;
  progress?: number;
  message?: string;
  actor_id?: string;
  actor_name?: string;
  created_at: string;
}

export type JobCounts = Partial<Record<JobStatus | "all", number>>;

export interface JobPage {
  data: Job[];
  total: number;
  page: number;
  limit: number;
  total_pages: number;
  counts: JobCounts;
  sources: string[];
}

export interface JobSummary {
  running: number;
  counts: JobCounts;
  finished: Job[];
}

export interface JobFilters {
  status?: JobStatus | "";
  source?: string;
  search?: string;
  from?: string;
  to?: string;
  page?: number;
  limit?: number;
  scope?: "all" | "";
  /** Only jobs this agent ran (the Runs page's agent filter). */
  agent_id?: string;
}

/** One day of the Runs throughput chart: jobs that finished that day. */
export interface JobDayCount {
  day: string; // YYYY-MM-DD
  completed: number;
  failed: number;
}

export interface BulkResult {
  id: string;
  ok: boolean;
  error?: string;
}
