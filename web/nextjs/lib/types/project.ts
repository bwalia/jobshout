import type { Priority, ProjectStatus, TaskStatus } from "./common";

export interface Project {
  id: string;
  org_id: string;
  name: string;
  description: string | null;
  status: ProjectStatus;
  priority: Priority;
  owner_id: string | null;
  due_date: string | null;
  created_at: string;
  updated_at: string;
}

export interface CreateProjectRequest {
  name: string;
  description?: string;
  priority?: Priority;
  due_date?: string;
}

export interface UpdateProjectRequest {
  name?: string;
  description?: string;
  status?: ProjectStatus;
  priority?: Priority;
  due_date?: string | null;
}

/** A task's live state: the status of its newest run. */
export type TaskRunStatus =
  | "queued"
  | "running"
  | "awaiting_approval"
  | "paused"
  | "stopped"
  | "completed"
  | "failed";

/** An action on the Tasks page. */
/** retry / cancel are offered on a stalled card (its agent run failed or went quiet). */
export type TaskControl = "pause" | "resume" | "stop" | "delete" | "retry" | "cancel";

export interface Task {
  id: string;
  project_id: string;
  parent_id: string | null;
  title: string;
  description: string | null;
  status: TaskStatus;
  priority: Priority;
  assigned_agent_id: string | null;
  assigned_user_id: string | null;
  story_points: number | null;
  due_date: string | null;
  position: number;
  created_by: string | null;
  created_at: string;
  updated_at: string;
  completed_at?: string | null;
  last_run_id?: string | null;
  last_run_status?: TaskRunStatus | null;
  /** A pause or stop asked for but not yet acted on by the running agent. */
  last_run_control?: "pause" | "stop" | null;
  /** What the signed-in user may do to this task now, worked out by the server. */
  controls?: TaskControl[];
  last_run_at?: string | null;
  metadata?: Record<string, unknown> | null;
  labels?: TaskLabel[];
  subtask_count?: number;
}

export interface TaskLabel {
  label: string;
  color: string;
}

export interface CreateTaskRequest {
  project_id: string;
  title: string;
  description?: string;
  /** Column to create the task in; the server defaults to backlog. */
  status?: TaskStatus;
  priority?: Priority;
  assigned_agent_id?: string;
  assigned_user_id?: string;
  story_points?: number;
  due_date?: string;
  parent_id?: string;
  metadata?: Record<string, unknown>;
}

export interface UpdateTaskRequest {
  title?: string;
  description?: string;
  status?: TaskStatus;
  priority?: Priority;
  assigned_agent_id?: string | null;
  assigned_user_id?: string | null;
  story_points?: number | null;
  due_date?: string | null;
  position?: number;
  /**
   * This task's own model, instead of the agent's. Omit to leave it as is;
   * an empty provider and model clear it. Read back from
   * metadata.model_override.
   */
  model_override?: TaskModelOverride;
}

export interface TaskModelOverride {
  provider: string;
  model: string;
}

export interface TaskComment {
  id: string;
  task_id: string;
  author_id: string | null;
  agent_id: string | null;
  body: string;
  created_at: string;
}

export interface Organization {
  id: string;
  name: string;
  slug: string;
  owner_id: string | null;
  created_at: string;
  updated_at: string;
}
