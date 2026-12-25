"use client";

import { useEffect, useRef } from "react";
import Link from "next/link";
import { useParams, useRouter, useSearchParams } from "next/navigation";
import {
  ArrowLeft,
  Ban,
  CheckCircle2,
  Newspaper,
  RotateCw,
  Send,
  Trash2,
} from "lucide-react";
import {
  useBlogArticles,
  blogKeys,
  useBlogConfig,
  useBlogRun,
  useCancelBlogRun,
  useDeleteBlogRun,
  usePublishBlogRun,
  usePublishBlogRunToInsights,
  useRetryBlogRun,
} from "@/lib/hooks/useBlog";
import { useQueryClient } from "@tanstack/react-query";
import { RunSteps } from "@/components/blog/RunSteps";
import { ArticleViewer } from "@/components/blog/ArticleViewer";
import { cn } from "@/lib/utils/cn";
import { blogRunTitle, nextPublishLabel, isBlogRunWriting } from "@/lib/types/blog";
import { useAgent } from "@/lib/hooks/useAgents";
import { agentHref } from "@/lib/agents/links";

export default function ArticleRunPage() {
  const params = useParams();
  const runId = String(params.runId ?? "");
  const searchParams = useSearchParams();
  const articleParam = searchParams.get("article");

  const router = useRouter();
  const qc = useQueryClient();
  const { data: run, isLoading, isError } = useBlogRun(runId);
  const { data: config } = useBlogConfig();
  const publish = usePublishBlogRun();
  const publishInsights = usePublishBlogRunToInsights();
  const retry = useRetryBlogRun();
  const cancel = useCancelBlogRun();
  const remove = useDeleteBlogRun();
  // The writer that owns the run (Article Writer, Content Writer or a clone):
  // the header names it and Back returns to its Workspace.
  const { data: writer } = useAgent(run?.agent_id ?? "");
  const backHref = run?.agent_id ? agentHref(run.agent_id, "workspace") : "/panel/artifacts";

  const writing = isBlogRunWriting(run?.status);
  const articleCount = run?.articles?.length ?? 0;
  const {
    data: articles,
    isLoading: articlesLoading,
  } = useBlogArticles(
    runId,
    Boolean(run) &&
      (run?.status === "completed" ||
        run?.status === "failed" ||
        run?.status === "cancelled" ||
        articleCount > 0),
    writing && articleCount > 0
  );

  const wasWriting = useRef(writing);
  useEffect(() => {
    if (wasWriting.current && !writing) {
      void qc.invalidateQueries({ queryKey: blogKeys.articles(runId) });
    }
    wasWriting.current = writing;
  }, [writing, runId, qc]);

  const selected =
    articles?.find((a) => a.id === articleParam) ?? articles?.[0] ?? null;
  const missingDeepLink =
    Boolean(articleParam) &&
    Boolean(articles) &&
    !articles!.some((a) => a.id === articleParam);

  function selectArticle(id: string) {
    router.replace(`/articles/${runId}?article=${id}`, { scroll: false });
  }

  if (isLoading) {
    // Mirrors the loaded layout (same gutter, rhythm, and grid) so the page
    // doesn't visibly reflow the moment the run arrives.
    return (
      <div className="space-y-6 p-6">
        <div className="space-y-2">
          <div className="h-4 w-24 animate-pulse rounded bg-muted" />
          <div className="h-8 w-64 max-w-full animate-pulse rounded bg-muted" />
          <div className="h-4 w-96 max-w-full animate-pulse rounded bg-muted" />
        </div>
        <div className="grid grid-cols-1 gap-6 lg:grid-cols-[15rem_minmax(0,1fr)] xl:grid-cols-[18rem_minmax(0,1fr)]">
          <div className="h-64 animate-pulse rounded-xl bg-muted" />
          <div className="h-[28rem] animate-pulse rounded-xl bg-muted" />
        </div>
      </div>
    );
  }

  if (isError || !run) {
    return (
      <div className="p-6">
        <div className="rounded-lg border border-destructive/50 bg-destructive/10 px-4 py-3 text-sm text-destructive">
          Could not load this run.
        </div>
      </div>
    );
  }

  const isPublished = Boolean(run.published_at);
  // A run with a website of its own files there, even on a ring with no CMS.
  const ownSite = run.options?.destination;
  const canPublish =
    (Boolean(config?.can_publish) || Boolean(ownSite)) &&
    run.status === "completed" &&
    !isPublished;
  const inInsights = Boolean(run.insights_published_at);
  const canPublishInsights =
    Boolean(config?.can_publish_insights) && run.status === "completed" && !inInsights;
  // Offer the CMS button when the CMS is set up, or when nothing is (so the
  // disabled button explains why). Where only Insights is configured, a dead
  // "Send to CMS" would just be noise.
  const showCmsAction =
    Boolean(ownSite) || config?.can_publish !== false || !config?.can_publish_insights;
  const finished = run.status !== "failed" && run.status !== "cancelled";

  return (
    // p-6: this route is deliberately kept outside the /panel/* system
    // (lib/panels.ts), so nothing above it supplies the page gutter that
    // every panel surface gets — without it the content sits flush against
    // the sidebar and viewport edges.
    <div className="space-y-6 p-6">
      {/* Header */}
      <div>
        <Link
          href={backHref}
          className="inline-flex items-center gap-1.5 text-sm text-muted-foreground transition-colors hover:text-foreground"
        >
          <ArrowLeft className="h-4 w-4" />
          {run.agent_id ? `Back to ${writer?.name ?? "the writer"}` : "Artifacts"}
        </Link>

        {/* Stacks on small screens: the action group is wider than what a
            phone leaves for the title when they share one row. */}
        <div className="mt-2 flex flex-col gap-3 sm:flex-row sm:items-start sm:justify-between sm:gap-4">
          <div className="min-w-0">
            <h1 className="break-words text-2xl font-bold tracking-tight text-foreground">
              {blogRunTitle(run)}
            </h1>
            <p className="mt-1 text-sm text-muted-foreground">
              {writer ? `Written by ${writer.name}` : "Article"} ·{" "}
              {new Date(run.created_at).toLocaleString()}
            </p>
          </div>

          <div className="flex flex-wrap items-center gap-2 sm:shrink-0">
            {(isBlogRunWriting(run.status) || run.status === "paused") && (
              <button
                type="button"
                disabled={cancel.isPending}
                onClick={() => {
                  if (confirm("Stop this run? Articles already written are kept.")) {
                    cancel.mutate(runId);
                  }
                }}
                className={cn(
                  "inline-flex items-center gap-2 rounded-md border border-border px-4 py-2 text-sm font-medium text-muted-foreground transition-colors hover:border-destructive/40 hover:text-destructive",
                  "disabled:cursor-not-allowed disabled:opacity-50"
                )}
              >
                <Ban className="h-4 w-4" />
                {cancel.isPending ? "Stopping..." : "Cancel"}
              </button>
            )}
            {(run.status === "failed" || run.status === "cancelled") && (
              <button
                type="button"
                disabled={retry.isPending}
                onClick={() => retry.mutate(runId)}
                className={cn(
                  "inline-flex items-center gap-2 rounded-md px-4 py-2 text-sm font-medium transition-colors",
                  "bg-primary text-primary-foreground hover:bg-primary/90",
                  "disabled:cursor-not-allowed disabled:opacity-50"
                )}
              >
                <RotateCw className="h-4 w-4" />
                {retry.isPending ? "Retrying..." : "Retry"}
              </button>
            )}
            {finished && config?.can_publish_insights ? (
              inInsights ? (
                <span className="inline-flex items-center gap-2 rounded-md border border-border px-4 py-2 text-sm font-medium text-foreground">
                  <CheckCircle2 className="h-4 w-4 shrink-0 text-status-done" />
                  In Insights review
                </span>
              ) : (
                <button
                  type="button"
                  disabled={!canPublishInsights || publishInsights.isPending}
                  onClick={() => publishInsights.mutate(runId)}
                  title={
                    run.status !== "completed"
                      ? "Wait for the articles to finish"
                      : "File each article in the JobShout.com Insights review queue"
                  }
                  className={cn(
                    "inline-flex items-center gap-2 rounded-md px-4 py-2 text-sm font-medium transition-colors",
                    "bg-primary text-primary-foreground hover:bg-primary/90",
                    "disabled:cursor-not-allowed disabled:opacity-50"
                  )}
                >
                  <Newspaper className="h-4 w-4" />
                  {publishInsights.isPending ? "Sending..." : "Send to Insights"}
                </button>
              )
            ) : null}
            {!showCmsAction ? null : finished && isPublished ? (
              <span className="inline-flex items-center gap-2 rounded-md border border-border px-4 py-2 text-sm font-medium text-foreground">
                <CheckCircle2 className="h-4 w-4 shrink-0 text-status-done" />
                {/* The namespace is server-provided free text; cap it so it
                    can't push the other actions off-screen. */}
                <span className="max-w-[16rem] truncate">
                  Drafted in {run.cms_namespace ?? "the CMS"}
                </span>
              </span>
            ) : run.status === "failed" || run.status === "cancelled" ? null : (
              <button
                type="button"
                disabled={!canPublish || publish.isPending}
                onClick={() => publish.mutate(runId)}
                title={
                  config?.can_publish === false && !ownSite
                    ? "Publishing needs the CMS connection configured on the server"
                    : run.status !== "completed"
                      ? "Wait for the articles to finish"
                      : undefined
                }
                className={cn(
                  "inline-flex items-center gap-2 rounded-md px-4 py-2 text-sm font-medium transition-colors",
                  "bg-primary text-primary-foreground hover:bg-primary/90",
                  "disabled:cursor-not-allowed disabled:opacity-50"
                )}
              >
                <Send className="h-4 w-4" />
                <span className="max-w-[16rem] truncate">
                  {publish.isPending ? "Sending..." : ownSite ? `Send to ${ownSite}` : "Send to CMS"}
                </span>
              </button>
            )}

            {/* Deleting forgets the run here; a draft already in the CMS stays
                put, since that is another system's content to manage. */}
            {!isBlogRunWriting(run.status) && (
              <button
                type="button"
                disabled={remove.isPending}
                onClick={() => {
                  if (confirm("Delete this run and its articles?")) {
                    remove.mutate(runId, {
                      onSuccess: () => router.push(backHref),
                    });
                  }
                }}
                className="inline-flex items-center gap-2 rounded-md border border-border px-3 py-2 text-sm font-medium text-muted-foreground transition-colors hover:border-destructive/40 hover:text-destructive disabled:opacity-50"
                aria-label="Delete run"
              >
                <Trash2 className="h-4 w-4" />
              </button>
            )}
          </div>
        </div>

        {config?.can_publish === false && config?.can_publish_insights === false && (
          <p className="mt-3 rounded-md border border-border bg-muted/40 px-3 py-2 text-xs text-muted-foreground">
            Publishing is unavailable — the server has no CMS or Insights
            connection configured. Articles can still be written, read and
            downloaded.
          </p>
        )}

        {inInsights && (
          <p className="mt-3 rounded-md border border-border bg-muted/40 px-3 py-2 text-xs text-muted-foreground">
            Filed {run.articles.length} article
            {run.articles.length === 1 ? "" : "s"} in JobShout.com Insights.
            Nothing is public until an editor approves it in the Insights
            review queue (/insights/review on jobshout.com).
          </p>
        )}

        {isPublished && (
          <p className="mt-3 rounded-md border border-border bg-muted/40 px-3 py-2 text-xs text-muted-foreground">
            Sent as {run.articles.length} draft
            {run.articles.length === 1 ? "" : "s"}. Nothing is live until
            it&apos;s published in the CMS.
          </p>
        )}

        {(run.status === "paused" || run.status === "pausing") && (
          <div className="mt-3 rounded-md border border-border bg-muted/40 px-3 py-2">
            <p className="text-2xs font-medium uppercase tracking-wide text-muted-foreground">
              {run.status === "paused" ? "Paused" : "Pausing after this article"}
            </p>
            <p className="mt-1 text-xs text-muted-foreground">
              Articles already written are kept.{" "}
              <Link href="/panel/tasks?status=paused" className="text-primary hover:underline">
                Resume it from Tasks
              </Link>
              .
            </p>
          </div>
        )}

        {run.status === "cancelled" && (
          <div className="mt-3 rounded-md border border-border bg-muted/40 px-3 py-2">
            <p className="text-2xs font-medium uppercase tracking-wide text-muted-foreground">
              Stopped by you
            </p>
            <p className="mt-1 text-xs text-muted-foreground">
              Articles already written are kept. Retry to finish the rest.
            </p>
          </div>
        )}

        {run.error_message && run.status !== "cancelled" && (
          <div className="mt-3 rounded-md border border-destructive/40 bg-destructive/5 px-3 py-2">
            <p className="text-2xs font-medium uppercase tracking-wide text-destructive/80">
              {run.status === "failed" ? "Run failed" : "Last action failed"}
            </p>
            {/* break-words, and its own scroll box: an upstream error can be a
                single unbroken string, which would otherwise widen the page. */}
            <p className="mt-1 max-h-32 overflow-y-auto whitespace-pre-wrap break-words text-xs text-destructive">
              {run.error_message}
            </p>
            {nextPublishLabel(run) && (
              <p className="mt-1 text-xs text-muted-foreground">{nextPublishLabel(run)}</p>
            )}
          </div>
        )}
      </div>

      {/* minmax(0,1fr) rather than 1fr: a plain 1fr track has an auto minimum,
          so a long code line or file path in the article would force the track
          wider than the viewport and push the whole page sideways.
          The sidebar margin also kicks in at lg, so the rail starts narrower
          there and only takes its full width at xl — otherwise the article
          column drops to ~450px at exactly 1024px. */}
      <div className="grid grid-cols-1 gap-6 lg:grid-cols-[15rem_minmax(0,1fr)] xl:grid-cols-[18rem_minmax(0,1fr)]">
        {/* Left rail: progress + article picker */}
        <div className="min-w-0 space-y-6">
          <section className="rounded-xl border border-border bg-card p-5 shadow-card">
            <h2 className="mb-4 text-xs font-semibold uppercase tracking-wide text-muted-foreground">
              Progress
            </h2>
            <RunSteps steps={run.steps} />
          </section>

          {articles && articles.length > 1 && (
            <section className="rounded-xl border border-border bg-card p-3 shadow-card">
              <h2 className="mb-2 px-2 text-xs font-semibold uppercase tracking-wide text-muted-foreground">
                Articles
              </h2>
              <ul className="space-y-0.5">
                {articles.map((a) => (
                  <li key={a.id}>
                    <button
                      type="button"
                      onClick={() => selectArticle(a.id)}
                      className={cn(
                        "w-full truncate rounded-md px-2 py-1.5 text-left text-xs transition-colors",
                        selected?.id === a.id
                          ? "bg-primary/10 font-medium text-primary"
                          : "text-muted-foreground hover:bg-accent hover:text-foreground"
                      )}
                    >
                      {/* The agent's title, falling back to the topic for runs
                          written before titles were stored. */}
                      {a.title || a.topic}
                    </button>
                  </li>
                ))}
              </ul>
            </section>
          )}
        </div>

        {/* Right: the article itself */}
        <section className="flex min-h-[28rem] min-w-0 flex-col rounded-xl border border-border bg-card p-5 shadow-card">
          {missingDeepLink && (
            <p className="mb-3 rounded-md border border-border bg-muted/40 px-3 py-2 text-xs text-muted-foreground">
              That article is no longer in this run. Showing another one.
            </p>
          )}
          {articlesLoading && !selected ? (
            <div className="flex flex-1 flex-col items-center justify-center text-center">
              <Newspaper className="h-10 w-10 animate-pulse text-muted-foreground/40" />
              <p className="mt-3 text-sm text-muted-foreground">Loading articles…</p>
            </div>
          ) : selected ? (
            <ArticleViewer article={selected} />
          ) : (
            <div className="flex flex-1 flex-col items-center justify-center text-center">
              <Newspaper className="h-10 w-10 text-muted-foreground/40" />
              <p className="mt-3 text-sm text-muted-foreground">
                {isBlogRunWriting(run.status)
                  ? `${writer?.name ?? "The writer"} is still working. This updates automatically.`
                  : run.status === "paused"
                    ? "Paused before its first article. Resume it from Tasks."
                  : run.status === "cancelled"
                    ? articleCount === 0
                      ? "This run was stopped before producing an article."
                      : "Stopped by you. Articles already written are kept."
                    : run.status === "failed" && articleCount === 0
                      ? "This run failed before producing an article."
                      : "No articles were produced."}
              </p>
            </div>
          )}
        </section>
      </div>
    </div>
  );
}
