"use client";

import { useCallback, useEffect, useRef, useState } from "react";
import * as Dialog from "@radix-ui/react-dialog";
import QRCode from "qrcode";
import { toast } from "sonner";
import { Check, Copy, Download, Eye, Loader2, Mail, QrCode, Share2, X } from "lucide-react";

import { downloadVideoRun } from "@/lib/api/videos";
import { apiErrorMessage } from "@/lib/api/client";
import { useShareVideoRun, useUnshareVideoRun } from "@/lib/hooks/useVideoRuns";
import { videoDownloadName, videoShareUrl, type VideoRun } from "@/lib/types/video";
import { cn } from "@/lib/utils";

import { BRANDS, BrandIcon, emailShareUrl, shareIntentUrl, type ShareNetwork } from "./brand-icons";

const NETWORKS: ShareNetwork[] = ["whatsapp", "linkedin", "facebook", "x", "telegram"];

/** Saves a blob under a file name through a temporary link. */
function saveBlob(blob: Blob, name: string) {
  const url = URL.createObjectURL(blob);
  const a = document.createElement("a");
  a.href = url;
  a.download = name;
  document.body.appendChild(a);
  a.click();
  a.remove();
  // Give the browser a moment to start the save before the URL goes away.
  setTimeout(() => URL.revokeObjectURL(url), 10_000);
}

/** Download the finished MP4 with a friendly name, showing progress. */
export function useVideoDownload(run: VideoRun) {
  const [progress, setProgress] = useState<number | null | undefined>(undefined);
  const busy = progress !== undefined;

  const download = useCallback(async () => {
    if (busy) return;
    setProgress(null);
    try {
      const blob = await downloadVideoRun(run.id, (f) => setProgress(f));
      saveBlob(blob, videoDownloadName(run));
      toast.success("Video downloaded");
    } catch (e) {
      toast.error(apiErrorMessage(e, "Could not download the video"));
    } finally {
      setProgress(undefined);
    }
  }, [busy, run]);

  return { download, busy, progress };
}

const bigButton =
  "inline-flex min-h-11 items-center justify-center gap-2 rounded-md px-4 text-sm font-semibold transition-colors focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring focus-visible:ring-offset-2 disabled:opacity-60";

/**
 * Share and Download for one finished video: large, labelled, always visible.
 * `compact` fits them into the history list.
 */
export function VideoShareActions({ run, compact = false }: { run: VideoRun; compact?: boolean }) {
  const [open, setOpen] = useState(false);
  const [shareUrl, setShareUrl] = useState("");
  const share = useShareVideoRun();
  const { download, busy, progress } = useVideoDownload(run);
  const title = run.title || run.topic || "My JobShout video";

  async function openShare() {
    if (run.share_id && run.is_public) {
      setShareUrl(videoShareUrl(run, window.location.origin));
      setOpen(true);
      return;
    }
    try {
      const shared = await share.mutateAsync(run.id);
      setShareUrl(shared.share_url || videoShareUrl(shared, window.location.origin));
      setOpen(true);
    } catch {
      // useShareVideoRun already said why.
    }
  }

  const downloadLabel = busy
    ? progress == null
      ? "Downloading…"
      : `Downloading ${Math.round(progress * 100)}%`
    : compact
      ? "Download"
      : "Download MP4";

  return (
    <>
      <div className={cn("flex flex-wrap gap-2", compact && "grid grid-cols-2")}>
        <button
          type="button"
          onClick={() => void openShare()}
          disabled={share.isPending}
          aria-label={`Share “${title}”`}
          aria-haspopup="dialog"
          className={cn(bigButton, "bg-primary text-primary-foreground hover:bg-primary/90", !compact && "min-w-32")}
        >
          {share.isPending ? <Loader2 className="h-4 w-4 animate-spin" aria-hidden /> : <Share2 className="h-4 w-4" aria-hidden />}
          Share
        </button>
        <button
          type="button"
          onClick={() => void download()}
          disabled={busy}
          aria-label={`Download “${title}” as MP4`}
          className={cn(
            bigButton,
            "relative overflow-hidden border border-border bg-card text-foreground hover:bg-secondary",
            !compact && "min-w-40"
          )}
        >
          {busy && progress != null && (
            <span
              className="absolute inset-y-0 left-0 bg-primary/15 transition-[width]"
              style={{ width: `${Math.round(progress * 100)}%` }}
              aria-hidden
            />
          )}
          <span className="relative inline-flex items-center gap-2">
            {busy ? <Loader2 className="h-4 w-4 animate-spin" aria-hidden /> : <Download className="h-4 w-4" aria-hidden />}
            <span aria-live="polite">{downloadLabel}</span>
          </span>
        </button>
      </div>
      {open && (
        <ShareDialog
          run={run}
          title={title}
          shareUrl={shareUrl}
          open={open}
          onOpenChange={setOpen}
          onShareUrl={setShareUrl}
        />
      )}
    </>
  );
}

/** True on touch-first devices, where "More options" (the OS share sheet) belongs. */
function isCoarsePointer(): boolean {
  return typeof window !== "undefined" && window.matchMedia?.("(pointer: coarse)").matches;
}

function canShareVideoFiles(): boolean {
  try {
    const probe = new File([new Uint8Array(1)], "probe.mp4", { type: "video/mp4" });
    return typeof navigator.canShare === "function" && navigator.canShare({ files: [probe] });
  } catch {
    return false;
  }
}

function ShareDialog({
  run,
  title,
  shareUrl,
  open,
  onOpenChange,
  onShareUrl,
}: {
  run: VideoRun;
  title: string;
  shareUrl: string;
  open: boolean;
  onOpenChange: (open: boolean) => void;
  onShareUrl: (url: string) => void;
}) {
  const share = useShareVideoRun();
  const unshare = useUnshareVideoRun();
  const [isPublic, setIsPublic] = useState(true);
  const [copied, setCopied] = useState(false);
  const [qr, setQr] = useState<string | null>(null);
  const [showQr, setShowQr] = useState(false);
  const [nativeShare, setNativeShare] = useState(false);
  const [videoFile, setVideoFile] = useState<File | null>(null);
  const [preparingFile, setPreparingFile] = useState(false);
  const copiedTimer = useRef<ReturnType<typeof setTimeout>>();

  // The OS share sheet: offered only where the browser has one. Where it can
  // take files (most phones), fetch the MP4 now — the share must start from
  // the tap itself, and a download first would lose it.
  useEffect(() => {
    if (!open || typeof navigator === "undefined" || typeof navigator.share !== "function") return;
    setNativeShare(true);
    if (!isCoarsePointer() || !canShareVideoFiles() || !run.video_url) return;
    let cancelled = false;
    setPreparingFile(true);
    fetch(run.video_url)
      .then((r) => (r.ok ? r.blob() : Promise.reject(new Error(String(r.status)))))
      .then((blob) => {
        if (cancelled) return;
        const file = new File([blob], videoDownloadName(run), { type: "video/mp4" });
        if (navigator.canShare?.({ files: [file] })) setVideoFile(file);
      })
      .catch(() => undefined) // the link is shared instead
      .finally(() => !cancelled && setPreparingFile(false));
    return () => {
      cancelled = true;
    };
  }, [open, run]);

  useEffect(() => () => clearTimeout(copiedTimer.current), []);

  useEffect(() => {
    if (!showQr || !shareUrl) return;
    QRCode.toDataURL(shareUrl, { width: 512, margin: 2, errorCorrectionLevel: "M" })
      .then(setQr)
      .catch(() => toast.error("Could not make the QR code"));
  }, [showQr, shareUrl]);

  async function copyLink() {
    try {
      await navigator.clipboard.writeText(shareUrl);
      setCopied(true);
      toast.success("Link copied");
      clearTimeout(copiedTimer.current);
      copiedTimer.current = setTimeout(() => setCopied(false), 2000);
    } catch {
      toast.error("Could not copy. Select the link and copy it instead.");
    }
  }

  async function shareNative() {
    const data: ShareData = { title, text: title, url: shareUrl };
    try {
      if (videoFile) {
        await navigator.share({ title, text: `${title}\n${shareUrl}`, files: [videoFile] });
      } else {
        await navigator.share(data);
      }
      toast.success("Shared");
    } catch (e) {
      if ((e as DOMException)?.name !== "AbortError") toast.error("Could not open the share sheet");
    }
  }

  async function togglePublic(next: boolean) {
    try {
      if (next) {
        const shared = await share.mutateAsync(run.id);
        onShareUrl(shared.share_url || videoShareUrl(shared, window.location.origin));
        toast.success("Public link is on");
      } else {
        await unshare.mutateAsync(run.id);
      }
      setIsPublic(next);
    } catch {
      // the hooks report errors
    }
  }

  const toggling = share.isPending || unshare.isPending;
  const off = !isPublic;
  const linkId = `share-link-${run.id}`;
  const poster = run.thumbnail_url;

  return (
    <Dialog.Root open={open} onOpenChange={onOpenChange}>
      <Dialog.Portal>
        <Dialog.Overlay className="fixed inset-0 z-50 bg-black/50 data-[state=open]:animate-in data-[state=open]:fade-in-0" />
        <Dialog.Content
          data-testid="video-share-dialog"
          className="fixed inset-x-0 bottom-0 z-50 max-h-[92vh] overflow-y-auto rounded-t-2xl border border-border bg-card p-5 shadow-xl focus:outline-none sm:inset-x-auto sm:bottom-auto sm:left-1/2 sm:top-1/2 sm:w-full sm:max-w-lg sm:-translate-x-1/2 sm:-translate-y-1/2 sm:rounded-xl sm:p-6"
        >
          <div className="mx-auto mb-3 h-1 w-10 rounded-full bg-border sm:hidden" aria-hidden />
          <div className="flex items-start justify-between gap-3">
            <div className="flex min-w-0 items-center gap-3">
              <div className="h-14 w-24 shrink-0 overflow-hidden rounded-md border border-border bg-black">
                {poster ? (
                  // eslint-disable-next-line @next/next/no-img-element
                  <img src={poster} alt="" className="h-full w-full object-cover" />
                ) : run.video_url ? (
                  <video src={`${run.video_url}#t=1`} muted playsInline preload="metadata" className="h-full w-full object-cover" aria-hidden />
                ) : null}
              </div>
              <div className="min-w-0">
                <Dialog.Title className="truncate text-base font-semibold">Share your video</Dialog.Title>
                <Dialog.Description className="truncate text-sm text-muted-foreground">{title}</Dialog.Description>
              </div>
            </div>
            <Dialog.Close
              aria-label="Close"
              className="inline-flex h-11 w-11 shrink-0 items-center justify-center rounded-md text-muted-foreground hover:bg-secondary hover:text-foreground focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring"
            >
              <X className="h-5 w-5" aria-hidden />
            </Dialog.Close>
          </div>

          <div className="mt-5 space-y-5">
            <div className="space-y-1.5">
              <label htmlFor={linkId} className="text-sm font-medium">
                Public link
              </label>
              <div className="flex gap-2">
                <input
                  id={linkId}
                  readOnly
                  value={off ? "Link is off" : shareUrl}
                  onFocus={(e) => e.currentTarget.select()}
                  disabled={off}
                  className="min-h-11 min-w-0 flex-1 rounded-md border border-input bg-background px-3 font-mono text-xs focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring disabled:opacity-60"
                />
                <button
                  type="button"
                  onClick={() => void copyLink()}
                  disabled={off}
                  className={cn(bigButton, "shrink-0 bg-primary text-primary-foreground hover:bg-primary/90")}
                >
                  {copied ? <Check className="h-4 w-4" aria-hidden /> : <Copy className="h-4 w-4" aria-hidden />}
                  <span aria-live="polite">{copied ? "Copied ✓" : "Copy link"}</span>
                </button>
              </div>
              <p className="text-xs text-muted-foreground">Anyone with the link can watch and download the video. No login needed.</p>
            </div>

            <fieldset disabled={off} className="space-y-2 disabled:opacity-50">
              <legend className="mb-2 text-sm font-medium">Share to</legend>
              <div className="grid grid-cols-3 gap-2">
                {NETWORKS.map((n) => (
                  <a
                    key={n}
                    href={off ? undefined : shareIntentUrl(n, shareUrl, title)}
                    target="_blank"
                    rel="noopener noreferrer"
                    aria-label={`Share on ${BRANDS[n].label} (opens in a new tab)`}
                    aria-disabled={off}
                    onClick={(e) => off && e.preventDefault()}
                    style={{ backgroundColor: BRANDS[n].color }}
                    className="inline-flex min-h-11 items-center justify-center gap-2 rounded-md px-2 text-sm font-semibold text-white hover:opacity-90 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring focus-visible:ring-offset-2"
                  >
                    <BrandIcon network={n} className="h-4 w-4" />
                    {BRANDS[n].label}
                  </a>
                ))}
                <a
                  href={off ? undefined : emailShareUrl(shareUrl, title)}
                  aria-label="Share by email"
                  aria-disabled={off}
                  onClick={(e) => off && e.preventDefault()}
                  className="inline-flex min-h-11 items-center justify-center gap-2 rounded-md border border-border bg-background px-2 text-sm font-semibold hover:bg-secondary focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring focus-visible:ring-offset-2"
                >
                  <Mail className="h-4 w-4" aria-hidden />
                  Email
                </a>
              </div>

              <div className="flex flex-wrap gap-2 pt-1">
                <button
                  type="button"
                  onClick={() => setShowQr((v) => !v)}
                  aria-expanded={showQr}
                  className={cn(bigButton, "border border-border bg-background hover:bg-secondary")}
                >
                  <QrCode className="h-4 w-4" aria-hidden />
                  {showQr ? "Hide QR code" : "Show QR code"}
                </button>
                {nativeShare && (
                  <button
                    type="button"
                    onClick={() => void shareNative()}
                    disabled={preparingFile}
                    className={cn(bigButton, "border border-border bg-background hover:bg-secondary")}
                  >
                    {preparingFile ? <Loader2 className="h-4 w-4 animate-spin" aria-hidden /> : <Share2 className="h-4 w-4" aria-hidden />}
                    {preparingFile ? "Preparing video…" : "More options"}
                  </button>
                )}
              </div>

              {showQr && (
                <div className="flex flex-col items-center gap-2 rounded-lg border border-border bg-white p-4">
                  {qr ? (
                    <>
                      {/* eslint-disable-next-line @next/next/no-img-element */}
                      <img src={qr} alt={`QR code for ${shareUrl}`} className="h-48 w-48" />
                      <a
                        href={qr}
                        download={videoDownloadName(run).replace(/\.mp4$/, "-qr.png")}
                        className={cn(bigButton, "border border-border bg-white text-neutral-900 hover:bg-neutral-100")}
                      >
                        <Download className="h-4 w-4" aria-hidden />
                        Download QR code (PNG)
                      </a>
                    </>
                  ) : (
                    <Loader2 className="h-6 w-6 animate-spin text-neutral-500" aria-label="Making the QR code" />
                  )}
                </div>
              )}
            </fieldset>

            <div className="flex flex-wrap items-center justify-between gap-3 border-t border-border pt-4">
              <span className="inline-flex items-center gap-1.5 text-sm text-muted-foreground">
                <Eye className="h-4 w-4" aria-hidden />
                {run.share_views === 1 ? "1 view" : `${run.share_views ?? 0} views`}
              </span>
              <div className="inline-flex min-h-11 items-center gap-3 text-sm font-medium">
                <span aria-hidden>Public link</span>
                <button
                  type="button"
                  role="switch"
                  aria-checked={isPublic}
                  aria-label={isPublic ? "Turn the public link off" : "Turn the public link on"}
                  disabled={toggling}
                  onClick={() => void togglePublic(!isPublic)}
                  className={cn(
                    "relative inline-flex h-7 w-12 shrink-0 items-center rounded-full transition-colors focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring focus-visible:ring-offset-2 disabled:opacity-60",
                    isPublic ? "bg-primary" : "bg-muted"
                  )}
                >
                  <span
                    className={cn(
                      "inline-block h-5 w-5 rounded-full bg-white shadow transition-transform",
                      isPublic ? "translate-x-6" : "translate-x-1"
                    )}
                  />
                </button>
              </div>
            </div>
            {off && (
              <p className="text-xs text-muted-foreground">
                The link is off: anyone who opens it sees &ldquo;video not found&rdquo;. Turn it back on to use the same
                link again.
              </p>
            )}
          </div>
        </Dialog.Content>
      </Dialog.Portal>
    </Dialog.Root>
  );
}
