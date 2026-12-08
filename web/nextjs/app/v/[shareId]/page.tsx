import type { Metadata } from "next";
import Link from "next/link";
import { headers } from "next/headers";
import { notFound } from "next/navigation";
import { Download, Eye, Sparkles } from "lucide-react";

import { getPublicVideo, isCrawler, requestOrigin } from "@/lib/public-video";
import { videoDownloadName } from "@/lib/types/video";

// Every view is counted and a link can be turned off at any time.
export const dynamic = "force-dynamic";

type Props = { params: { shareId: string } };

function frameSize(portrait: boolean) {
  return portrait ? { width: 720, height: 1280 } : { width: 1280, height: 720 };
}

/**
 * Open Graph and Twitter Card tags, so WhatsApp, LinkedIn, Facebook, X and
 * Telegram show the thumbnail, title and description when the link is pasted.
 */
export async function generateMetadata({ params }: Props): Promise<Metadata> {
  const video = await getPublicVideo(params.shareId, false);
  if (!video) {
    return { title: "Video not found · JobShout", robots: { index: false, follow: false } };
  }
  const pageUrl = `${requestOrigin()}/v/${video.share_id}`;
  const size = frameSize(video.portrait);
  const images = video.thumbnail_url
    ? [{ url: video.thumbnail_url, secureUrl: video.thumbnail_url, type: "image/jpeg", ...size, alt: video.title }]
    : undefined;
  return {
    title: `${video.title} · JobShout`,
    description: video.description,
    alternates: { canonical: pageUrl },
    // Shared on purpose, but not something to put in search results.
    robots: { index: false, follow: false },
    openGraph: {
      type: "video.other",
      siteName: "JobShout",
      url: pageUrl,
      title: video.title,
      description: video.description,
      images,
      videos: [{ url: video.video_url, secureUrl: video.video_url, type: "video/mp4", ...size }],
    },
    twitter: {
      card: images ? "summary_large_image" : "summary",
      title: video.title,
      description: video.description,
      images: images?.map((i) => i.url),
    },
  };
}

function formatDuration(seconds: number): string {
  const s = Math.max(0, Math.round(seconds));
  return `${Math.floor(s / 60)}:${String(s % 60).padStart(2, "0")}`;
}

export default async function SharedVideoPage({ params }: Props) {
  const countView = !isCrawler(headers().get("user-agent"));
  const video = await getPublicVideo(params.shareId, countView);
  if (!video) notFound();

  const downloadName = videoDownloadName({ title: video.title, topic: "", created_at: video.created_at });
  const downloadHref = `${video.video_url}${video.video_url.includes("?") ? "&" : "?"}download=${encodeURIComponent(downloadName)}`;

  return (
    <main className="min-h-screen bg-background text-foreground">
      <header className="border-b border-border">
        <div className="mx-auto flex max-w-4xl items-center justify-between px-4 py-3">
          <Link href="/" aria-label="JobShout home" className="inline-flex items-center">
            {/* eslint-disable-next-line @next/next/no-img-element */}
            <img src="/brand/lockup.svg" alt="JobShout" className="h-7 dark:hidden" />
            {/* eslint-disable-next-line @next/next/no-img-element */}
            <img src="/brand/lockup-on-dark.svg" alt="JobShout" className="hidden h-7 dark:block" />
          </Link>
          <Link
            href="/signup"
            className="inline-flex min-h-11 items-center rounded-md px-4 text-sm font-semibold text-primary hover:bg-secondary"
          >
            Sign up free
          </Link>
        </div>
      </header>

      <article className="mx-auto max-w-4xl space-y-5 px-4 py-6 sm:py-10">
        <div className={video.portrait ? "mx-auto max-w-sm" : ""}>
          <video
            controls
            playsInline
            preload="metadata"
            poster={video.thumbnail_url || undefined}
            src={video.video_url}
            className="max-h-[80vh] w-full rounded-xl border border-border bg-black"
          >
            Your browser cannot play this video. <a href={downloadHref}>Download it</a> instead.
          </video>
        </div>

        <div className="flex flex-col gap-4 sm:flex-row sm:items-start sm:justify-between">
          <div className="min-w-0 space-y-1">
            <h1 className="font-display text-2xl font-semibold leading-tight sm:text-3xl">{video.title}</h1>
            {video.description && video.description !== video.title && (
              <p className="text-sm text-muted-foreground">{video.description}</p>
            )}
            <p className="inline-flex items-center gap-1.5 text-xs text-muted-foreground">
              {formatDuration(video.duration_seconds)}
              <span aria-hidden>·</span>
              <Eye className="h-3.5 w-3.5" aria-hidden />
              {video.views === 1 ? "1 view" : `${video.views} views`}
            </p>
          </div>
          <a
            href={downloadHref}
            download={downloadName}
            className="inline-flex min-h-11 shrink-0 items-center justify-center gap-2 rounded-md border border-border bg-card px-5 text-sm font-semibold hover:bg-secondary focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring focus-visible:ring-offset-2"
          >
            <Download className="h-4 w-4" aria-hidden />
            Download MP4
          </a>
        </div>

        <aside className="flex flex-col items-start gap-3 rounded-xl border border-border bg-card p-5 sm:flex-row sm:items-center sm:justify-between">
          <div className="flex items-start gap-3">
            <Sparkles className="mt-0.5 h-5 w-5 shrink-0 text-primary" aria-hidden />
            <div>
              <p className="font-semibold">Made with JobShout</p>
              <p className="text-sm text-muted-foreground">
                Give the Video Producer a topic and it writes, voices and edits a video like this one.
              </p>
            </div>
          </div>
          <Link
            href="/signup"
            className="inline-flex min-h-11 shrink-0 items-center justify-center rounded-md bg-primary px-5 text-sm font-semibold text-primary-foreground hover:bg-primary/90 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring focus-visible:ring-offset-2"
          >
            Make your own video
          </Link>
        </aside>
      </article>
    </main>
  );
}
