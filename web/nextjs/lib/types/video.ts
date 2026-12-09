export type VideoRunStatus = "scripting" | "queued" | "rendering" | "done" | "failed" | "cancelled";

export interface VideoShot {
  narration: string;
  visual: string;
}

export interface VideoBrief {
  seconds: number;
  format: string;
  voice: string;
  style?: string;
  motion: boolean;
  /** "omni" when Gemini Omni Flash animates the shots; absent for the workstation. */
  motion_engine?: string;
  captions: boolean;
  notes?: string;
}

/**
 * One Video Producer launch. `stage` and `message` are what the agent is doing
 * right now: writing the script, waiting for the workstation, then the
 * workstation's own steps ("motion" · "Animating shot 4 of 10").
 */
export interface VideoRun {
  id: string;
  org_id: string;
  task_id?: string;
  agent_id?: string;
  topic: string;
  brief: VideoBrief;
  title: string;
  shots: VideoShot[];
  status: VideoRunStatus;
  stage: string;
  progress: number;
  message: string;
  error?: string;
  notes: string[];
  video_url?: string;
  duration_seconds: number;
  motion_model?: string;
  /** Expected workstation minutes for the render. */
  estimate_minutes: number;
  /** A frame of the finished video, for previews. */
  thumbnail_url?: string;
  /** Public link slug (/v/<share_id>), set the first time the owner shares. */
  share_id?: string;
  /** Whether the public link works. Turning it off keeps the slug. */
  is_public: boolean;
  share_views: number;
  shared_at?: string;
  created_at: string;
  started_at?: string;
  finished_at?: string;
  updated_at: string;
}

export function isVideoRunActive(status: VideoRunStatus): boolean {
  return status === "scripting" || status === "queued" || status === "rendering";
}

/** A run with its public watch-page URL, as share/unshare return it. */
export interface SharedVideoRun extends VideoRun {
  share_url: string;
}

/** What the public watch page /v/<share_id> shows. */
export interface PublicVideo {
  share_id: string;
  title: string;
  description: string;
  video_url: string;
  thumbnail_url?: string;
  duration_seconds: number;
  portrait: boolean;
  views: number;
  created_at: string;
}

/** The public watch page for a shared run, on this site's origin. */
export function videoShareUrl(run: Pick<VideoRun, "share_id">, origin: string): string {
  return run.share_id ? `${origin.replace(/\/$/, "")}/v/${run.share_id}` : "";
}

/** jobshout-video-<title>-<yyyy-mm-dd>.mp4 — the server's DownloadName. */
export function videoDownloadName(run: Pick<VideoRun, "title" | "topic" | "created_at">): string {
  const slug = (run.title || run.topic || "")
    .toLowerCase()
    .replace(/[^a-z0-9]+/g, "-")
    .replace(/^-+|-+$/g, "")
    .slice(0, 60)
    .replace(/-+$/g, "");
  const created = new Date(run.created_at);
  const date = Number.isNaN(created.getTime()) ? new Date() : created;
  return `jobshout-video${slug ? `-${slug}` : ""}-${date.toISOString().slice(0, 10)}.mp4`;
}
