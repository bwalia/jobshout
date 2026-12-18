import Link from "next/link";
import type { Metadata } from "next";
import { notFound } from "next/navigation";
import { ArrowLeftIcon, ArrowRightIcon, NewspaperIcon } from "@/components/icons";
import { Badge, EmptyState, ErrorNotice, buttonClass } from "@/components/ui";
import {
  archiveHref,
  buildArchiveTree,
  dayLabel,
  filterPosts,
  monthLabel,
  monthName,
  parseWeek,
  recentWeeks,
  weekLabel,
  type ArchiveFilter,
} from "@/lib/blog-archive";
import { KIND_META, isInsightKind } from "@/lib/insights";
import { loadArchiveIndex } from "@/lib/insights-archive";
import { BlogSidebar } from "./BlogSidebar";

export const ARCHIVE_PAGE_SIZE = 20;

type RawParams = { year?: string; month?: string; week?: string };

/** URL segments → a validated filter; null when they are not a real year/month/Monday. */
export function parseArchiveParams(p: RawParams): ArchiveFilter | null {
  if (p.week !== undefined) return parseWeek(p.week) ? { week: p.week } : null;
  const f: ArchiveFilter = {};
  if (p.year !== undefined) {
    if (!/^\d{4}$/.test(p.year)) return null;
    f.year = Number(p.year);
  }
  if (p.month !== undefined) {
    if (!/^(0[1-9]|1[0-2])$/.test(p.month)) return null;
    f.month = Number(p.month);
  }
  return f;
}

export function parsePage(v: string | string[] | undefined): number | null {
  const s = Array.isArray(v) ? v[0] : v;
  if (s === undefined || s === "") return 1;
  return /^[1-9]\d{0,4}$/.test(s) ? Number(s) : null;
}

function heading(f: ArchiveFilter): string {
  if (f.week) return weekLabel(f.week);
  if (f.year && f.month) return monthLabel(f.year, f.month);
  if (f.year) return String(f.year);
  return "Archive";
}

export function archiveMetadata(f: ArchiveFilter | null, page: number | null): Metadata {
  if (!f || !page) return { title: "Not found" };
  const label = heading(f);
  const title = f.week || f.year ? `${label} · Insights archive` : "Insights archive";
  return {
    title: page > 1 ? `${title} · Page ${page}` : title,
    description: f.week || f.year
      ? `Everything published on JobShout Insights — ${label}.`
      : "Every article, post, podcast and video published on JobShout Insights, by year, month and week.",
    alternates: {
      canonical: archiveHref({ ...f, page }),
      types: { "application/rss+xml": "/insights/rss.xml" },
    },
  };
}

function Chip({ href, active, children }: { href: string; active: boolean; children: React.ReactNode }) {
  return (
    <Link
      href={href}
      aria-current={active ? "page" : undefined}
      className={`inline-flex min-h-11 items-center gap-2 rounded-pill border px-3.5 text-sm font-medium transition-colors duration-200 sm:min-h-9 ${
        active
          ? "border-shout/40 bg-shout/10 text-shout"
          : "border-line bg-surface text-body hover:border-edge hover:text-ink"
      }`}
    >
      {children}
    </Link>
  );
}

/** The archive listing for /insights/archive[/yyyy[/mm]] and /insights/archive/week/yyyy-mm-dd. */
export async function FullArchivePage({
  filter,
  page,
}: {
  filter: ArchiveFilter | null;
  page: number | null;
}) {
  if (!filter || !page) notFound();
  const { posts, complete } = await loadArchiveIndex();
  const filtered = filter.week || filter.year;
  const matching = filterPosts(posts, filter);
  // A period with nothing in it is not a page (unless the API was unreachable).
  if (filtered && complete && matching.length === 0) notFound();
  const pages = Math.max(1, Math.ceil(matching.length / ARCHIVE_PAGE_SIZE));
  if (page > pages) notFound();
  const shown = matching.slice((page - 1) * ARCHIVE_PAGE_SIZE, page * ARCHIVE_PAGE_SIZE);

  const tree = buildArchiveTree(posts);
  const weeks = recentWeeks(posts, 4);
  const selectedYear = filter.year ?? (filter.week ? Number(filter.week.slice(0, 4)) : undefined);
  const yearMonths = tree.years.find((y) => y.year === filter.year)?.months ?? [];

  return (
    <div className="mx-auto max-w-board px-5 pb-12 pt-8 sm:px-8 sm:pt-12">
      <Link
        href={filtered ? archiveHref() : "/insights"}
        className="inline-flex min-h-[44px] items-center gap-2 text-sm font-medium text-mute transition-colors duration-200 hover:text-ink"
      >
        <ArrowLeftIcon className="h-4 w-4" />
        {filtered ? "Full archive" : "Insights"}
      </Link>

      <div className="mt-6 grid gap-12 lg:grid-cols-[minmax(0,1fr)_19rem] lg:gap-14">
        <div className="min-w-0">
          <header>
            <p className="text-xs font-semibold uppercase tracking-[0.16em] text-mute">Insights archive</p>
            <h1 className="mt-3 font-display text-3xl font-semibold leading-[1.1] tracking-[-0.025em] text-ink sm:text-[2.5rem]">
              {heading(filter)}
            </h1>
            <p className="mt-3 text-base text-mute">
              {matching.length} {matching.length === 1 ? "item" : "items"}
              {pages > 1 ? ` · page ${page} of ${pages}` : ""}
            </p>
          </header>

          {!complete ? (
            <div className="mt-6">
              <ErrorNotice
                title="Part of the archive could not be loaded"
                body="The Insights API did not answer, so this list may be incomplete. Refresh in a moment."
              />
            </div>
          ) : null}

          {tree.years.length ? (
            <div className="mt-8 space-y-4">
              <nav aria-label="Filter by year">
                <ul className="flex flex-wrap gap-2">
                  <li>
                    <Chip href={archiveHref()} active={!filtered}>
                      All
                    </Chip>
                  </li>
                  {tree.years.map((y) => (
                    <li key={y.year}>
                      <Chip href={archiveHref({ year: y.year })} active={filter.year === y.year && !filter.month}>
                        {y.year}
                        <span className="text-xs tabular-nums text-mute">{y.count}</span>
                      </Chip>
                    </li>
                  ))}
                </ul>
              </nav>
              {filter.year && yearMonths.length ? (
                <nav aria-label={`Filter ${filter.year} by month`}>
                  <ul className="flex flex-wrap gap-2">
                    {[...yearMonths].reverse().map((m) => (
                      <li key={m.month}>
                        <Chip
                          href={archiveHref({ year: filter.year, month: m.month })}
                          active={filter.month === m.month}
                        >
                          {monthName(m.month)}
                          <span className="text-xs tabular-nums text-mute">{m.count}</span>
                        </Chip>
                      </li>
                    ))}
                  </ul>
                </nav>
              ) : null}
              {weeks.length ? (
                <nav aria-label="Filter by week">
                  <ul className="flex flex-wrap gap-2">
                    {weeks.map((w) => (
                      <li key={w.start}>
                        <Chip href={archiveHref({ week: w.start })} active={filter.week === w.start}>
                          {weekLabel(w.start)}
                          <span className="text-xs tabular-nums text-mute">{w.count}</span>
                        </Chip>
                      </li>
                    ))}
                  </ul>
                </nav>
              ) : null}
            </div>
          ) : null}

          {shown.length ? (
            <ol className="mt-8 divide-y divide-line border-y border-line">
              {shown.map((p) => (
                <li key={p.slug} className="py-5">
                  <article>
                    <h2 className="text-lg font-semibold leading-snug tracking-[-0.01em] text-ink">
                      <Link
                        href={`/insights/${p.slug}`}
                        className="transition-colors duration-200 hover:text-shout"
                      >
                        {p.title}
                      </Link>
                    </h2>
                    <p className="mt-1.5 flex flex-wrap items-center gap-x-2.5 gap-y-1 text-sm text-mute">
                      <time dateTime={p.published_at}>{dayLabel(p.published_at)}</time>
                      {isInsightKind(p.kind) ? (
                        <>
                          <span aria-hidden className="h-1 w-1 rounded-full bg-edge" />
                          <span>{KIND_META[p.kind].label}</span>
                        </>
                      ) : null}
                    </p>
                    {p.summary ? (
                      <p className="mt-2 line-clamp-2 text-sm leading-relaxed text-body">{p.summary}</p>
                    ) : null}
                    {p.topics.length ? (
                      <ul className="mt-3 flex flex-wrap gap-1.5" aria-label="Topics">
                        {p.topics.map((t) => (
                          <li key={t.slug}>
                            <Badge>{t.name}</Badge>
                          </li>
                        ))}
                      </ul>
                    ) : null}
                  </article>
                </li>
              ))}
            </ol>
          ) : complete ? (
            <div className="mt-8">
              <EmptyState
                icon={<NewspaperIcon className="h-6 w-6" />}
                title="Nothing published yet"
                body="Articles, posts, podcasts and videos will be listed here as they are published."
              />
            </div>
          ) : null}

          {pages > 1 ? (
            <nav aria-label="Archive pages" className="mt-8 flex items-center justify-between gap-4">
              {page > 1 ? (
                <Link href={archiveHref({ ...filter, page: page - 1 })} rel="prev" className={buttonClass("secondary", "md")}>
                  <ArrowLeftIcon className="h-4 w-4" />
                  Newer
                </Link>
              ) : (
                <span />
              )}
              <span className="text-sm text-mute">
                Page {page} of {pages}
              </span>
              {page < pages ? (
                <Link href={archiveHref({ ...filter, page: page + 1 })} rel="next" className={buttonClass("secondary", "md")}>
                  Older
                  <ArrowRightIcon className="h-4 w-4" />
                </Link>
              ) : (
                <span />
              )}
            </nav>
          ) : null}
        </div>

        <BlogSidebar posts={posts} active={filter} expandYear={selectedYear} />
      </div>
    </div>
  );
}
