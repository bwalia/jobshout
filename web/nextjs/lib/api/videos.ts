import { apiClient } from "@/lib/api/client";
import type { SharedVideoRun, VideoRun } from "@/lib/types/video";

// Videos start through POST /tasks/launch (New task, Run task, chat), so the
// launch fields live in one schema on the server. This module reads the runs
// and cancels, shares and downloads one.

export async function listVideoRuns(): Promise<VideoRun[]> {
  const { data } = await apiClient.get<{ data: VideoRun[] }>("/videos/runs");
  return Array.isArray(data.data) ? data.data : [];
}

export async function cancelVideoRun(id: string): Promise<VideoRun> {
  const { data } = await apiClient.post<VideoRun>(`/videos/runs/${encodeURIComponent(id)}/cancel`);
  return data;
}

/** Turns a finished video's public link on (made the first time) and returns it. */
export async function shareVideoRun(id: string): Promise<SharedVideoRun> {
  const { data } = await apiClient.post<SharedVideoRun>(`/videos/runs/${encodeURIComponent(id)}/share`);
  return data;
}

/** Turns the public link off. Sharing again brings the same link back. */
export async function unshareVideoRun(id: string): Promise<SharedVideoRun> {
  const { data } = await apiClient.post<SharedVideoRun>(`/videos/runs/${encodeURIComponent(id)}/unshare`);
  return data;
}

/**
 * Fetches a finished video's MP4 through the owner-only download route (which
 * redirects to the file), reporting progress as a fraction (or null while the
 * size is unknown).
 */
export async function downloadVideoRun(
  id: string,
  onProgress?: (fraction: number | null) => void
): Promise<Blob> {
  const { data } = await apiClient.get<Blob>(`/videos/runs/${encodeURIComponent(id)}/download`, {
    responseType: "blob",
    onDownloadProgress: (e) => onProgress?.(e.total ? e.loaded / e.total : null),
  });
  return data;
}
