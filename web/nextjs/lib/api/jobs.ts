import { apiClient } from "@/lib/api/client";
import type { BulkResult, Job, JobAction, JobDayCount, JobEvent, JobFilters, JobPage, JobSummary } from "@/lib/types/job";

function clean(params: JobFilters): Record<string, string | number> {
  const out: Record<string, string | number> = {};
  for (const [k, v] of Object.entries(params)) {
    if (v !== undefined && v !== null && v !== "") out[k] = v as string | number;
  }
  return out;
}

export async function listJobs(params: JobFilters = {}): Promise<JobPage> {
  const { data } = await apiClient.get<JobPage>("/jobs", { params: clean(params) });
  return data;
}

export async function getJob(id: string): Promise<Job> {
  const { data } = await apiClient.get<Job>(`/jobs/${id}`);
  return data;
}

export async function getJobEvents(id: string): Promise<JobEvent[]> {
  const { data } = await apiClient.get<{ data: JobEvent[] }>(`/jobs/${id}/events`);
  return data.data;
}

export async function getJobSummary(since?: string): Promise<JobSummary> {
  const { data } = await apiClient.get<JobSummary>("/jobs/summary", { params: since ? { since } : {} });
  return data;
}

/** Jobs finished per day (oldest first, quiet days as zeros) in the browser's time zone. */
export async function getJobThroughput(days: number, scope: "all" | "" = ""): Promise<JobDayCount[]> {
  const tz = Intl.DateTimeFormat().resolvedOptions().timeZone || "UTC";
  const params: Record<string, string | number> = { days, tz };
  if (scope) params.scope = scope;
  const { data } = await apiClient.get<{ data: JobDayCount[] }>("/jobs/throughput", { params });
  return data.data;
}

/** One agent's use, from the jobs table (GET /jobs/agents). */
export interface AgentUse {
  agent_id: string;
  last_at: string;
  last_status: string;
  runs: number;
  failed: number;
}

export async function getAgentUsage(scope: "all" | "" = ""): Promise<AgentUse[]> {
  const { data } = await apiClient.get<{ data: AgentUse[] }>("/jobs/agents", { params: scope ? { scope } : {} });
  return data.data ?? [];
}

/** Runs one action. Delete answers with no body; retry with the new job. */
export async function jobAction(id: string, action: JobAction): Promise<Job | null> {
  if (action === "delete") {
    await apiClient.delete(`/jobs/${id}`);
    return null;
  }
  const { data } = await apiClient.post<Job | { message: string }>(`/jobs/${id}/${action}`);
  return data && "id" in data ? data : null;
}

export async function bulkJobAction(
  action: Exclude<JobAction, "retry">,
  ids: string[]
): Promise<{ results: BulkResult[]; succeeded: number; failed: number }> {
  const { data } = await apiClient.post("/jobs/bulk", { action, ids });
  return data;
}

export async function clearCompletedJobs(): Promise<{ deleted: number }> {
  const { data } = await apiClient.post("/jobs/clear-completed");
  return data;
}
