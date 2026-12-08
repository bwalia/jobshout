import {
  Bot,
  Clapperboard,
  Download,
  FileText,
  Image as ImageIcon,
  type LucideIcon,
  Mail,
  MessageSquare,
  Search,
  Timer,
  Upload,
  Workflow,
  Zap,
} from "lucide-react";
import { THEME_BADGE } from "@/lib/status-colors";
import { taskResultHref } from "@/lib/run-links";
import type { Job, JobStatus } from "@/lib/types/job";

export const JOB_STATUS: Record<JobStatus, { label: string; badge: string; dot: string }> = {
  running: { label: "Running", badge: THEME_BADGE.info, dot: "bg-status-progress" },
  pending: { label: "Pending", badge: THEME_BADGE.muted, dot: "bg-muted-foreground/50" },
  paused: { label: "Paused", badge: THEME_BADGE.warning, dot: "bg-signal-warn" },
  completed: { label: "Completed", badge: THEME_BADGE.success, dot: "bg-status-done" },
  failed: { label: "Failed", badge: THEME_BADGE.danger, dot: "bg-destructive" },
  stopped: { label: "Stopped", badge: "bg-muted text-foreground/70", dot: "bg-foreground/40" },
};

/** The tabs across the top of the Tasks menu, in order. */
export const JOB_TABS: { value: JobStatus | ""; label: string }[] = [
  { value: "", label: "All" },
  { value: "running", label: "Running" },
  { value: "pending", label: "Pending" },
  { value: "paused", label: "Paused" },
  { value: "completed", label: "Completed" },
  { value: "failed", label: "Failed" },
  { value: "stopped", label: "Stopped" },
];

const TYPE_ICONS: Record<string, LucideIcon> = {
  agent_run: Bot,
  video_generation: Clapperboard,
  workflow: Workflow,
  chat: MessageSquare,
  image_generation: ImageIcon,
  import: Upload,
  export: Download,
  email_send: Mail,
  file_processing: Upload,
  report: FileText,
  scraping: Search,
  scheduled_run: Timer,
  action: Zap,
};

export function jobIcon(type: string): LucideIcon {
  return TYPE_ICONS[type] ?? Bot;
}

/** "Started 2 min ago", "Took 1m 45s · Finished today, 2:15 PM", ... */
export function jobTiming(j: Job, now = Date.now()): string {
  const started = j.started_at ?? j.created_at;
  switch (j.status) {
    case "pending":
      return `Queued ${ago(j.created_at, now)}`;
    case "running":
      return `Started ${ago(started, now)}`;
    case "paused":
      return `Paused ${ago(j.paused_at ?? j.updated_at, now)}`;
    default: {
      const end = j.completed_at ?? j.stopped_at ?? j.updated_at;
      const took = duration(new Date(end).getTime() - new Date(started).getTime());
      const verb = j.status === "completed" ? "Finished" : j.status === "failed" ? "Failed" : "Stopped";
      return `${took ? `Took ${took} · ` : ""}${verb} ${when(end, now)}`;
    }
  }
}

export function ago(iso: string, now = Date.now()): string {
  const s = Math.max(0, Math.round((now - new Date(iso).getTime()) / 1000));
  if (s < 45) return "just now";
  const m = Math.round(s / 60);
  if (m < 60) return `${m} min ago`;
  const h = Math.round(m / 60);
  if (h < 24) return `${h} h ago`;
  const d = Math.round(h / 24);
  return d === 1 ? "yesterday" : `${d} days ago`;
}

export function duration(ms: number): string {
  if (!Number.isFinite(ms) || ms <= 0) return "";
  const s = Math.round(ms / 1000);
  if (s < 60) return `${s}s`;
  const m = Math.floor(s / 60);
  if (m < 60) return `${m}m ${s % 60}s`;
  const h = Math.floor(m / 60);
  return `${h}h ${m % 60}m`;
}

/** "today, 2:15 PM", "yesterday, 9:02 AM", "3 Dec, 4:40 PM". */
export function when(iso: string, now = Date.now()): string {
  const d = new Date(iso);
  const time = d.toLocaleTimeString(undefined, { hour: "numeric", minute: "2-digit" });
  const today = new Date(now);
  const yesterday = new Date(now - 86400000);
  if (d.toDateString() === today.toDateString()) return `today, ${time}`;
  if (d.toDateString() === yesterday.toDateString()) return `yesterday, ${time}`;
  return `${d.toLocaleDateString(undefined, { day: "numeric", month: "short" })}, ${time}`;
}

export interface JobLink {
  href: string;
  label: string;
  external: boolean;
}

/**
 * Where "View result" goes: what the work made (a video, an email) when it
 * says so, else the agent's board card with its run, else nothing.
 */
export function jobResultLink(j: Job): JobLink | null {
  const url = typeof j.result?.url === "string" ? j.result.url : "";
  if (url) {
    return { href: url, label: j.result?.label || "View result", external: /^https?:/i.test(url) };
  }
  if (j.board_task_id) {
    return {
      href: taskResultHref(j.board_task_id, j.run_kind === "task_run" ? j.run_id : null),
      label: "View result",
      external: false,
    };
  }
  return null;
}

/** Toast line for a job that just finished. */
export function finishedMessage(j: Job): string {
  if (j.status === "failed") return `“${j.title}” failed${j.error_message ? `: ${j.error_message}` : "."}`;
  if (j.type === "video_generation") return "Your video is ready.";
  return `“${j.title}” is finished.`;
}
