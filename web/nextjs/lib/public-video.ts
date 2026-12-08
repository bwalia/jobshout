import { cache } from "react";
import { headers } from "next/headers";

import type { PublicVideo } from "@/lib/types/video";

/**
 * Server-side access to shared videos for the public watch page. Inside the
 * cluster it calls the API directly (API_INTERNAL_URL); NEXT_PUBLIC_API_URL is
 * baked into the image at build time and names the public host.
 */
function apiBase(): string {
  return (process.env.API_INTERNAL_URL || "http://127.0.0.1:8080").replace(/\/$/, "");
}

/** Link-preview fetchers and crawlers: they render the page but are not views. */
const NOT_A_VIEWER =
  /bot|crawl|spider|slurp|facebookexternalhit|facebot|linkedin|whatsapp|telegram|slack|discord|embedly|skype|pinterest|vkshare|preview|headless/i;

export function isCrawler(userAgent: string | null): boolean {
  return !userAgent || NOT_A_VIEWER.test(userAgent);
}

/**
 * A shared video, or null when the link is unknown, turned off or not ready.
 * cache(): metadata and the page share one read per request.
 */
export const getPublicVideo = cache(async (shareId: string, countView: boolean): Promise<PublicVideo | null> => {
  if (!/^[A-Za-z0-9]{8,32}$/.test(shareId)) return null;
  try {
    const res = await fetch(
      `${apiBase()}/api/v1/public/videos/${encodeURIComponent(shareId)}${countView ? "?view=1" : ""}`,
      { cache: "no-store", signal: AbortSignal.timeout(8000) }
    );
    if (!res.ok) return null;
    return (await res.json()) as PublicVideo;
  } catch {
    return null;
  }
});

/** This request's public origin (https://jobshout.co.uk on prod). */
export function requestOrigin(): string {
  const h = headers();
  const host = h.get("x-forwarded-host") ?? h.get("host") ?? "jobshout.co.uk";
  const local = /^(localhost|127\.0\.0\.1)(:|$)/.test(host);
  const proto = h.get("x-forwarded-proto")?.split(",")[0]?.trim() || (local ? "http" : "https");
  return `${proto}://${host}`;
}
