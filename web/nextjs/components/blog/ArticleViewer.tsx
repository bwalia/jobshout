"use client";

import { useState } from "react";
import { useQueryClient } from "@tanstack/react-query";
import { toast } from "sonner";
import ReactMarkdown from "react-markdown";
import remarkGfm from "remark-gfm";
import {
  Check,
  Code2,
  Copy,
  Download,
  ExternalLink,
  FileText,
  Link2,
  Loader2,
  Newspaper,
  RefreshCw,
  Send,
} from "lucide-react";
import { apiErrorMessage, isRequestTimeout } from "@/lib/api/client";
import { redrawBlogArticleImages, resendBlogArticle } from "@/lib/api/blog";
import { RegenerateCoverControl } from "@/components/blog/RegenerateCoverControl";
import { blogKeys } from "@/lib/hooks/useBlog";
import { cn } from "@/lib/utils/cn";
import { MermaidDiagram } from "@/components/blog/MermaidDiagram";
import { StoredImage } from "@/components/image/StoredImage";
import { ImageModelPicker, type ImageModelSelection } from "@/components/image/ImageModelPicker";
import type { BlogArticle, BlogReference } from "@/lib/types/blog";

type Tab = "article" | "sources" | "markdown" | "html";

const TABS: { id: Tab; label: string; icon: React.ElementType }[] = [
  { id: "article", label: "Article", icon: Newspaper },
  { id: "sources", label: "Sources", icon: Link2 },
  { id: "markdown", label: "Markdown", icon: FileText },
  { id: "html", label: "HTML", icon: Code2 },
];

/**
 * Shows one generated article three ways: rendered as prose, as the raw
 * markdown the LLM wrote, and as the HTML that gets sent to the CMS.
 *
 * The markdown and HTML views are byte-for-byte what the server holds — no
 * reformatting — so either can be used to check exactly what will be published.
 * The HTML is shown as source rather than rendered: the point of the tab is to
 * see the markup, and the Article tab already covers how it reads.
 */
export function ArticleViewer({ article }: { article: BlogArticle }) {
  const [tab, setTab] = useState<Tab>("article");
  const [copied, setCopied] = useState(false);
  const [redrawing, setRedrawing] = useState(false);
  // The image model for this article's pictures, from the same list as the
  // Image Generator. Drives both Redraw images and Regenerate cover.
  const [imageChoice, setImageChoice] = useState<ImageModelSelection>({ provider: "", model: "" });
  const [resending, setResending] = useState(false);
  const qc = useQueryClient();

  async function resendToOpsAPI() {
    // The button is disabled while in flight; the server also refuses a
    // second resend of the same article until the first is done.
    if (resending) return;
    setResending(true);
    try {
      const updated = await resendBlogArticle(article.id);
      const r = updated.last_resend;
      const where = r?.namespace ? ` in ${r.namespace}` : "";
      if (r?.result === "created") {
        toast.success(`Filed a new draft${where}`, {
          description: article.post_uuid
            ? "The earlier post was no longer in the CMS, so the article was filed again."
            : undefined,
        });
      } else {
        toast.success(`Updated the post${where}`, {
          description: r?.post_status ? `Its status is unchanged: ${r.post_status}.` : undefined,
        });
      }
    } catch (e) {
      if (isRequestTimeout(e)) {
        toast.info("Still sending", {
          description: "Reload this page in a minute to see whether the resend went through.",
        });
      } else {
        toast.error(apiErrorMessage(e, "Could not resend the article to OpsAPI"));
      }
    } finally {
      // The outcome is recorded on the article either way.
      await qc.invalidateQueries({ queryKey: blogKeys.articles(article.run_id) });
      setResending(false);
    }
  }

  async function redrawImages() {
    setRedrawing(true);
    try {
      const res = await redrawBlogArticleImages(article.id, imageChoice);
      await qc.invalidateQueries({ queryKey: blogKeys.articles(article.run_id) });
      const description = res.notes.length ? res.notes.join("; ") : undefined;
      const done = [
        res.cover_redrawn ? "the cover" : "",
        res.figures_drawn ? `${res.figures_drawn} figure${res.figures_drawn === 1 ? "" : "s"}` : "",
      ].filter(Boolean);
      // Success only for what changed: a redraw that kept everything (say the
      // image store is full) must not read as done.
      if (done.length === 0) {
        toast.error("Nothing was redrawn", { description });
      } else if (res.notes.length) {
        toast.warning(`Redrew ${done.join(" and ")}`, { description });
      } else {
        toast.success(`Redrew ${done.join(" and ")}${article.post_uuid ? " and updated the CMS post" : ""}`);
      }
    } catch (e) {
      if (isRequestTimeout(e)) {
        // The server keeps drawing after the browser stops waiting and saves
        // what it draws: on the workstation a redraw takes up to 20 minutes.
        toast.info("Still redrawing", {
          description:
            "The image service takes up to 20 minutes. Reload this page then to see the new images and what the redraw did.",
        });
      } else {
        toast.error(apiErrorMessage(e, "Could not redraw the images"));
      }
    } finally {
      setRedrawing(false);
    }
  }

  // Articles written before references were stored have none, so this is
  // always a list rather than possibly undefined.
  const references = article.references ?? [];
  const referenceCount = references.length;

  async function copyMarkdown() {
    try {
      await navigator.clipboard.writeText(article.markdown);
      setCopied(true);
      window.setTimeout(() => setCopied(false), 1500);
    } catch {
      // Clipboard is unavailable outside a secure context; the Download
      // button is the fallback, so failing quietly is fine here.
    }
  }

  function downloadMarkdown() {
    const blob = new Blob([article.markdown], { type: "text/markdown" });
    const url = URL.createObjectURL(blob);
    const a = document.createElement("a");
    a.href = url;
    a.download = `${article.slug}.md`;
    a.click();
    URL.revokeObjectURL(url);
  }

  return (
    <div className="flex min-h-0 w-full min-w-0 flex-1 flex-col">
      {/* The cover image, when the run drew one. Above the header rather than
          inside it: it is the article's opening image, and a reader scanning a
          list of articles recognises the picture before the filename. */}
      {article.cover_image_url && (
        <StoredImage
          src={article.cover_image_url}
          alt={article.cover_image_meta?.alt || article.title || article.topic}
          className="mb-3 aspect-video w-full rounded-lg border border-border object-cover"
        />
      )}

      {/* The image model and the actions it drives. Always shown, so an
          article without a cover can still be redrawn with a chosen model. */}
      <div className="mb-3 flex flex-wrap items-center gap-2">
        <label htmlFor={`image-model-${article.id}`} className="text-xs text-muted-foreground">
          Image model
        </label>
        <ImageModelPicker
          id={`image-model-${article.id}`}
          value={imageChoice}
          onChange={setImageChoice}
          disabled={redrawing}
          className="max-w-xs py-1.5 text-xs"
        />
        <button
          type="button"
          onClick={() => void redrawImages()}
          disabled={redrawing}
          title={
            article.post_uuid
              ? "Redraw the cover and in-article figures, and update the CMS post"
              : "Redraw the cover and in-article figures"
          }
          className="inline-flex items-center gap-1.5 rounded-md border border-border px-2.5 py-1.5 text-xs text-muted-foreground transition-colors hover:bg-accent hover:text-foreground disabled:opacity-50"
        >
          {redrawing ? (
            <Loader2 className="h-3.5 w-3.5 animate-spin" />
          ) : (
            <RefreshCw className="h-3.5 w-3.5" />
          )}
          {redrawing ? "Redrawing…" : "Redraw images"}
        </button>
        {article.cover_image_url && (
          <RegenerateCoverControl article={article} choice={imageChoice} disabled={redrawing} />
        )}
      </div>

      {/* Header: file path + actions */}
      <div className="flex items-start justify-between gap-4 border-b border-border pb-3">
        <div className="min-w-0">
          <h2 className="truncate text-base font-semibold text-foreground">
            {article.title || article.topic}
          </h2>
          <p className="mt-0.5 truncate text-2xs text-muted-foreground">
            {/* The topic is what was asked for; the title above is what the
                agent decided to write. Showing both makes that visible. */}
            Topic: {article.topic}
          </p>
          <p className="mt-0.5 truncate font-mono text-2xs text-muted-foreground">
            {article.path} · {article.word_count.toLocaleString()}{" "}
            {article.word_count === 1 ? "word" : "words"} ·{" "}
            {referenceCount === 1 ? "1 source" : `${referenceCount} sources`}
          </p>
        </div>
        <div className="flex shrink-0 items-center gap-2">
          <button
            type="button"
            onClick={() => void resendToOpsAPI()}
            disabled={resending}
            aria-busy={resending}
            title={
              article.post_uuid
                ? "Send this article to OpsAPI again: updates its existing post (status and URL unchanged), or files a new draft if the post was deleted"
                : "Send this article to OpsAPI as a new draft, without rewriting it"
            }
            className="inline-flex items-center gap-1.5 rounded-md border border-border px-2.5 py-1.5 text-xs text-muted-foreground transition-colors hover:bg-accent hover:text-foreground disabled:opacity-50"
          >
            {resending ? (
              <Loader2 className="h-3.5 w-3.5 animate-spin" />
            ) : (
              <Send className="h-3.5 w-3.5" />
            )}
            {resending ? "Sending…" : "Resend to OpsAPI"}
          </button>
          <button
            type="button"
            onClick={copyMarkdown}
            className="inline-flex items-center gap-1.5 rounded-md border border-border px-2.5 py-1.5 text-xs text-muted-foreground transition-colors hover:bg-accent hover:text-foreground"
          >
            {copied ? (
              <Check className="h-3.5 w-3.5" />
            ) : (
              <Copy className="h-3.5 w-3.5" />
            )}
            {copied ? "Copied" : "Copy"}
          </button>
          <button
            type="button"
            onClick={downloadMarkdown}
            className="inline-flex items-center gap-1.5 rounded-md border border-border px-2.5 py-1.5 text-xs text-muted-foreground transition-colors hover:bg-accent hover:text-foreground"
          >
            <Download className="h-3.5 w-3.5" />
            .md
          </button>
        </div>
      </div>
      {article.image_redraw && <LastRedraw redraw={article.image_redraw} />}
      {article.last_resend && <LastResend resend={article.last_resend} />}
      <ArticleBlocks article={article} />
      <FiguresToCheck figures={article.unchecked_figures ?? []} />

      {/* Tabs. Sticky rather than an inner scroll region: the page scrolls in
          the shell's <main>, and nothing between it and this component has a
          bounded height, so an overflow-y-auto here never actually scrolls —
          the tab bar just scrolled away with the article. Pinning it keeps
          view switching reachable mid-article. -mx-5/px-5 bleeds it across
          the card's padding so content scrolls under a full-width bar. */}
      <div className="sticky top-0 z-10 -mx-5 border-b border-border bg-card px-5">
        <nav className="-mb-px flex gap-0" aria-label="Article view">
          {TABS.map(({ id, label, icon: Icon }) => (
            <button
              key={id}
              type="button"
              onClick={() => setTab(id)}
              className={cn(
                "inline-flex items-center gap-2 border-b-2 px-4 py-2.5 text-sm font-medium transition-colors",
                tab === id
                  ? "border-primary text-foreground"
                  : "border-transparent text-muted-foreground hover:border-border hover:text-foreground"
              )}
              aria-current={tab === id ? "page" : undefined}
            >
              <Icon className="h-4 w-4" />
              {label}
            </button>
          ))}
        </nav>
      </div>

      <div className="min-w-0 pt-5">
        {tab === "article" ? (
          <article
            className={cn(
              "prose prose-sm w-full min-w-0 max-w-none dark:prose-invert",
              // Wide content scrolls inside its own box rather than widening
              // the page: long code lines and tables are common in these
              // articles and must not push the layout sideways.
              "prose-pre:overflow-x-auto",
              "[&_table]:block [&_table]:overflow-x-auto",
              // The default prose palette is its own greyscale; bind it to the
              // app's tokens so it tracks the theme like everything else.
              "prose-headings:font-display prose-headings:tracking-tight",
              "prose-a:text-primary prose-a:no-underline hover:prose-a:underline",
              "[&_:not(pre)>code]:rounded [&_:not(pre)>code]:bg-muted [&_:not(pre)>code]:px-1 [&_:not(pre)>code]:py-0.5",
              "prose-code:before:content-none prose-code:after:content-none",
              "prose-pre:border prose-pre:border-border prose-pre:bg-muted/60 prose-pre:text-foreground",
              "prose-th:text-foreground prose-blockquote:border-l-primary/40"
            )}
          >
            <ReactMarkdown
              remarkPlugins={[remarkGfm]}
              components={{
                pre({ children }) {
                  return <>{children}</>;
                },
                code({ className, children, node: _node, ...props }) {
                  if (/language-mermaid/.test(className ?? "")) {
                    return <MermaidDiagram chart={String(children)} />;
                  }
                  const isBlock = /language-/.test(className ?? "");
                  if (isBlock) {
                    return (
                      <pre className="overflow-x-auto rounded-lg border border-border bg-muted/60 p-4">
                        <code className={className}>{children}</code>
                      </pre>
                    );
                  }
                  return (
                    <code className={className} {...props}>
                      {children}
                    </code>
                  );
                },
                // Inline figures are stored at /api/v1/images/file/… —
                // a relative <img> hits this Next.js origin and 404s, which
                // is why the prompt was showing as a broken image's alt text.
                // object-contain keeps labels on flow/comparison figures
                // visible; a fixed 3:2 crop used to cut them off.
                img({ src, alt }) {
                  if (!src) return null;
                  const fromStore =
                    src.startsWith("/api/v1/images/") || src.startsWith("data:");
                  if (fromStore) {
                    return (
                      <StoredImage
                        src={src}
                        alt={alt ?? ""}
                        width={article.cover_image_meta?.width}
                        height={article.cover_image_meta?.height}
                        loading="lazy"
                        className="mx-auto my-4 h-auto max-w-full rounded-lg border border-border object-contain"
                      />
                    );
                  }
                  return (
                    // eslint-disable-next-line @next/next/no-img-element
                    <img
                      src={src}
                      alt={alt ?? ""}
                      loading="lazy"
                      className="mx-auto my-4 max-w-full rounded-lg border border-border"
                    />
                  );
                },
              }}
            >
              {article.markdown}
            </ReactMarkdown>
          </article>
        ) : tab === "sources" ? (
          <SourceList references={references} />
        ) : (
          <pre className="whitespace-pre-wrap break-words rounded-lg border border-border bg-muted/40 p-4 font-mono text-xs leading-relaxed text-foreground">
            {tab === "html"
              ? article.html ||
                "This article was generated before HTML conversion existed. It is converted on the way to the CMS."
              : article.markdown}
          </pre>
        )}
      </div>
    </div>
  );
}

/**
 * The sources behind an article, numbered as the article cites them.
 *
 * Every entry here was retrieved and had a claim verified against it — these
 * are not reading suggestions. An article with none is worth noticing, so the
 * empty state says so plainly rather than rendering nothing.
 */
function SourceList({ references }: { references: BlogReference[] }) {
  if (references.length === 0) {
    return (
      <div className="rounded-lg border border-dashed border-border p-6 text-center">
        <p className="text-sm text-muted-foreground">
          This article cites no sources.
        </p>
        <p className="mt-1 text-2xs text-muted-foreground">
          Articles written before sourced generation, or where the writer used
          none of the research, have an empty list.
        </p>
      </div>
    );
  }

  return (
    <ol className="space-y-2">
      {references.map((ref, i) => (
        <li
          key={ref.url}
          className="flex gap-3 rounded-md border border-border bg-background/40 p-3"
        >
          <span className="shrink-0 font-mono text-2xs text-muted-foreground">
            [{i + 1}]
          </span>
          <div className="min-w-0 flex-1">
            <a
              href={ref.url}
              target="_blank"
              rel="noopener noreferrer"
              className="inline-flex items-center gap-1.5 text-sm font-medium text-primary hover:underline"
            >
              <span className="truncate">{ref.title || ref.url}</span>
              <ExternalLink className="h-3 w-3 shrink-0" />
            </a>
            <p className="mt-0.5 truncate text-2xs text-muted-foreground">
              {ref.site}
              {ref.published_at &&
                ` · ${new Date(ref.published_at).toLocaleDateString()}`}
            </p>
          </div>
        </li>
      ))}
    </ol>
  );
}

const BLOCK_KINDS: Record<string, string> = {
  calculator: "Calculator",
  lead: "Lead form",
  poll: "Poll",
  quiz: "Quiz",
  survey: "Survey",
  chart: "Chart",
  download: "Download",
  newsletter: "Newsletter sign-up",
  booking: "Booking",
  recommendation: "Recommendation",
};

/** The form's public address, from its embed code. */
function formLink(embed?: string): string | undefined {
  return embed?.match(/data-opsapi-form="(https:\/\/[^"]+)"/)?.[1];
}

/**
 * The article's interactive blocks: what each is, whether it was built, and
 * why not when a block that was asked for could not be.
 */
function ArticleBlocks({ article }: { article: BlogArticle }) {
  const blocks = article.blocks ?? [];
  if (blocks.length === 0) return null;
  const live = article.post_status === "published";
  return (
    <div className="mb-3 rounded-md border border-border bg-muted/40 px-3 py-2 text-xs text-muted-foreground">
      <p className="font-medium text-foreground">Interactive blocks</p>
      <ul className="mt-1 space-y-1">
        {blocks.map((b) => {
          const link = formLink(b.embed_html);
          const kind = BLOCK_KINDS[b.kind] ?? "Form";
          return (
            <li key={b.key} className={b.status === "not_built" ? "text-destructive" : undefined}>
              <span className="font-medium">{kind}</span>
              {b.title && b.title !== kind ? `: ${b.title}` : ""}
              {" · "}
              {b.status === "not_built"
                ? `Not built: ${b.reason || "no reason was given"}`
                : b.status === "existing"
                  ? "The website's own form, as it is"
                  : live
                    ? "Built, checked and live with the post"
                    : "Built and checked: a draft on the website that goes live with the post"}
              {link && (b.status === "existing" || live) && (
                <>
                  {" · "}
                  <a href={link} target="_blank" rel="noreferrer" className="underline hover:text-foreground">
                    Open the form
                  </a>
                </>
              )}
            </li>
          );
        })}
      </ul>
    </div>
  );
}

/** Figures in the article that no source or checked block supports. */
function FiguresToCheck({ figures }: { figures: string[] }) {
  if (figures.length === 0) return null;
  return (
    <div className="mb-3 rounded-md border border-amber-500/40 bg-amber-500/5 px-3 py-2 text-xs text-muted-foreground">
      <p className="font-medium text-foreground">Figures to check before this goes live</p>
      <p className="mt-0.5">No source the writer read, and no block it checked, gives these numbers.</p>
      <ul className="mt-1 list-disc space-y-0.5 pl-4">
        {figures.map((f, i) => (
          <li key={i}>{f}</li>
        ))}
      </ul>
    </div>
  );
}

/** The outcome of the last Resend to OpsAPI. */
function LastResend({ resend }: { resend: NonNullable<BlogArticle["last_resend"]> }) {
  const when = new Date(resend.at).toLocaleString();
  const where = resend.namespace ? ` in ${resend.namespace}` : "";
  const what =
    resend.result === "updated"
      ? `updated post ${resend.post_uuid ?? ""}${where}`
      : resend.result === "created"
        ? `filed new draft ${resend.post_uuid ?? ""}${where}`
        : `failed${where}`;
  return (
    <div
      className={cn(
        "mb-3 rounded-md border px-3 py-2 text-xs",
        resend.result === "failed"
          ? "border-destructive/40 bg-destructive/5 text-destructive"
          : "border-border bg-muted/40 text-muted-foreground"
      )}
    >
      <p>
        Last resend to OpsAPI, {when}: {what}.
      </p>
      {resend.error && <p className="mt-1 break-words">{resend.error}</p>}
    </div>
  );
}

/** What the last Redraw images did, and why anything was not redrawn. */
function LastRedraw({ redraw }: { redraw: NonNullable<BlogArticle["image_redraw"]> }) {
  const drew =
    [
      redraw.cover_redrawn ? "the cover" : "",
      redraw.figures_drawn ? `${redraw.figures_drawn} figure${redraw.figures_drawn === 1 ? "" : "s"}` : "",
    ]
      .filter(Boolean)
      .join(" and ") || "nothing";
  return (
    <div className="mb-3 rounded-md border border-border bg-muted/40 px-3 py-2 text-xs text-muted-foreground">
      <p>
        Last redraw, {new Date(redraw.at).toLocaleString()}: drew {drew}.
      </p>
      {redraw.notes.length > 0 && (
        <ul className="mt-1 list-disc space-y-0.5 pl-4">
          {redraw.notes.map((n, i) => (
            <li key={i}>{n}</li>
          ))}
        </ul>
      )}
    </div>
  );
}
