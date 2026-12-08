/** The Kanban board of every project's tasks (it lives under Projects). */
export const BOARD_HREF = "/panel/projects?board=1";

/** The board with extra query parameters (task, run, new, filters). */
export function boardHref(params?: URLSearchParams | Record<string, string>): string {
  const q = new URLSearchParams(params instanceof URLSearchParams ? params : params ?? {});
  q.set("board", "1");
  return `/panel/projects?${q.toString()}`;
}

/** Deep link that opens a board task with its History focused on a run. */
export function taskResultHref(taskId: string, runId?: string | null): string {
  const params: Record<string, string> = { task: taskId };
  if (runId) params.run = runId;
  return boardHref(params);
}

/** Org Runs hub, optionally scoped to an agent or failures only. */
export function runsHubHref(opts?: {
  agentId?: string | null;
  status?: string | null;
  failed?: boolean;
}): string {
  const params = new URLSearchParams();
  if (opts?.agentId) params.set("agent", opts.agentId);
  if (opts?.status) params.set("status", opts.status);
  if (opts?.failed) params.set("failed", "1");
  const q = params.toString();
  return q ? `/panel/runs?${q}` : "/panel/runs";
}
